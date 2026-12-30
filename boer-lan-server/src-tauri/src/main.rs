#![cfg_attr(not(debug_assertions), windows_subsystem = "windows")]

use serde::{Deserialize, Serialize};
use std::cmp::Ordering;
use std::env;
use std::fs;
#[cfg(target_os = "windows")]
use std::os::windows::process::CommandExt;
use std::path::PathBuf;
use std::net::TcpListener;
use std::process::{Child, Command, Stdio};
use std::sync::Mutex;
use std::time::{Duration, Instant, SystemTime, UNIX_EPOCH};
use tauri::Manager;

struct AppState {
    backend_process: Mutex<Option<Child>>,
    port_file: PathBuf,
    // Windows Job Object 句柄：外壳进程无论以何种方式退出，系统都会结束其中的后端进程。
    #[allow(dead_code)]
    backend_job: Mutex<Option<usize>>,
}

#[derive(Debug, Serialize, Deserialize)]
struct TrialState {
    #[serde(rename = "machineHash", default)]
    machine_hash: String,
    #[serde(rename = "firstSeenAt")]
    first_seen_at: u64,
    #[serde(rename = "lastSeenAt")]
    last_seen_at: u64,
    #[serde(rename = "launchCount", default)]
    launch_count: u64,
    #[serde(rename = "policyVersion", default)]
    policy_version: u32,
    #[serde(rename = "appVersion", default)]
    app_version: String,
}

#[derive(Debug, Serialize)]
struct TrialStatus {
    valid: bool,
    message: String,
    expires_at: Option<u64>,
    remaining_seconds: u64,
}

#[cfg(target_os = "windows")]
const CREATE_NO_WINDOW: u32 = 0x08000000;
const DEVICE_TCP_PORT: u16 = 38400;
const BACKEND_STOP_TIMEOUT: Duration = Duration::from_secs(5);
const TRIAL_DURATION_DAYS: u64 = 99_999_999_999_999;
const SECONDS_PER_DAY: u64 = 24 * 60 * 60;
const TRIAL_DURATION_SECONDS: u64 = TRIAL_DURATION_DAYS * SECONDS_PER_DAY;
const ROLLBACK_LEEWAY_SECONDS: u64 = 10 * 60;
const TRIAL_POLICY_VERSION: u32 = 6;
const APP_IDENTIFIER: &str = "com.boer.lan-server";

fn normalize_version(raw: &str) -> String {
    raw.trim()
        .trim_start_matches(|ch| ch == 'v' || ch == 'V')
        .to_string()
}

fn current_app_version(app: &tauri::AppHandle) -> String {
    normalize_version(&app.package_info().version.to_string())
}

fn parse_version_parts(raw: &str) -> Vec<u32> {
    let normalized = normalize_version(raw);
    if normalized.is_empty() {
        return Vec::new();
    }

    normalized
        .split('.')
        .map(|part| part.parse::<u32>().unwrap_or(0))
        .collect()
}

fn compare_versions(left: &str, right: &str) -> Ordering {
    let left_parts = parse_version_parts(left);
    let right_parts = parse_version_parts(right);
    let max_len = left_parts.len().max(right_parts.len());

    for index in 0..max_len {
        let left_part = *left_parts.get(index).unwrap_or(&0);
        let right_part = *right_parts.get(index).unwrap_or(&0);
        match left_part.cmp(&right_part) {
            Ordering::Equal => continue,
            ordering => return ordering,
        }
    }

    Ordering::Equal
}

fn trial_reset_reason(state: &TrialState, current_version: &str) -> Option<String> {
    if state.policy_version < TRIAL_POLICY_VERSION {
        return Some(format!(
            "policy version changed {} -> {}",
            state.policy_version, TRIAL_POLICY_VERSION
        ));
    }
    if compare_versions(current_version, &state.app_version) == Ordering::Greater {
        return Some(format!(
            "app version upgraded {} -> {}",
            normalize_version(&state.app_version),
            current_version
        ));
    }
    None
}

fn sync_trial_version(state: &mut TrialState, current_version: &str) -> bool {
    let stored_version = normalize_version(&state.app_version);
    if compare_versions(&stored_version, current_version) == Ordering::Equal {
        if state.app_version == current_version {
            return false;
        }

        state.app_version = current_version.to_string();
        return true;
    }

    false
}

fn reset_trial_state(state: &mut TrialState, current_version: &str, now: u64) {
    state.first_seen_at = now;
    state.last_seen_at = now;
    state.launch_count = 0;
    state.policy_version = TRIAL_POLICY_VERSION;
    state.app_version = current_version.to_string();
}

#[cfg(not(debug_assertions))]
fn backend_binary_name() -> &'static str {
    #[cfg(target_os = "windows")]
    {
        "backend-server.exe"
    }

    #[cfg(not(target_os = "windows"))]
    {
        "backend-server"
    }
}

fn parse_backend_port(raw: &str) -> Result<u16, String> {
    raw.trim()
        .parse::<u16>()
        .map_err(|err| format!("invalid backend port: {err}"))
        .and_then(|port| {
            if port == 0 {
                Err("invalid backend port: 0".to_string())
            } else {
                Ok(port)
            }
        })
}

#[cfg(not(debug_assertions))]
fn resolve_resource_dir(resource_dir: Option<PathBuf>) -> Result<PathBuf, String> {
    let backend_name = backend_binary_name();
    let mut candidates = Vec::new();

    if let Some(dir) = resource_dir.clone() {
        candidates.push(dir);
    }

    if let Ok(exe_path) = std::env::current_exe() {
        if let Some(exe_dir) = exe_path.parent() {
            candidates.push(exe_dir.to_path_buf());
            candidates.push(exe_dir.join("resources"));
        }
    }

    for dir in candidates {
        if dir.join(backend_name).exists() {
            return Ok(dir);
        }
    }

    resource_dir.ok_or_else(|| format!("failed to locate {backend_name}"))
}

fn now_seconds() -> Result<u64, String> {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|duration| duration.as_secs())
        .map_err(|err| format!("failed to resolve current time: {err}"))
}

fn format_remaining_seconds(remaining_seconds: u64) -> String {
    if remaining_seconds == 0 {
        return "不足 1 分钟".to_string();
    }

    const HOUR_SECONDS: u64 = 60 * 60;

    if remaining_seconds >= SECONDS_PER_DAY {
        return format!(
            "{} 天",
            (remaining_seconds + SECONDS_PER_DAY - 1) / SECONDS_PER_DAY
        );
    }

    if remaining_seconds >= HOUR_SECONDS {
        return format!(
            "{} 小时",
            (remaining_seconds + HOUR_SECONDS - 1) / HOUR_SECONDS
        );
    }

    format!("{} 分钟", ((remaining_seconds + 59) / 60).max(1))
}

fn trial_state_path(app: &tauri::AppHandle) -> Result<PathBuf, String> {
    resolve_shared_data_dir(app).map(|dir| dir.join("server-trial-state.json"))
}

fn resolve_home_dir() -> Result<PathBuf, String> {
    #[cfg(target_os = "windows")]
    {
        if let Some(value) = env::var_os("USERPROFILE") {
            return Ok(PathBuf::from(value));
        }
        let drive = env::var_os("HOMEDRIVE");
        let path = env::var_os("HOMEPATH");
        if let (Some(drive), Some(path)) = (drive, path) {
            let mut base = PathBuf::from(drive);
            base.push(path);
            return Ok(base);
        }
    }

    #[cfg(not(target_os = "windows"))]
    {
        if let Some(value) = env::var_os("HOME") {
            return Ok(PathBuf::from(value));
        }
    }

    Err("failed to resolve home directory".to_string())
}

fn resolve_shared_data_dir(_app: &tauri::AppHandle) -> Result<PathBuf, String> {
    if let Some(value) = env::var_os("BOERLAN_DATA_DIR") {
        let trimmed = PathBuf::from(value);
        if !trimmed.as_os_str().is_empty() {
            return Ok(trimmed);
        }
    }

    let home_dir = resolve_home_dir()?;
    #[cfg(target_os = "macos")]
    {
        return Ok(home_dir
            .join("Library")
            .join("Application Support")
            .join(APP_IDENTIFIER));
    }

    #[cfg(target_os = "windows")]
    {
        if let Some(appdata) = env::var_os("APPDATA") {
            return Ok(PathBuf::from(appdata).join(APP_IDENTIFIER));
        }
        return Ok(home_dir
            .join("AppData")
            .join("Roaming")
            .join(APP_IDENTIFIER));
    }

    #[cfg(all(not(target_os = "macos"), not(target_os = "windows")))]
    {
        if let Some(xdg_data_home) = env::var_os("XDG_DATA_HOME") {
            return Ok(PathBuf::from(xdg_data_home).join(APP_IDENTIFIER));
        }
        Ok(home_dir.join(".local").join("share").join(APP_IDENTIFIER))
    }
}

fn write_trial_state(path: &PathBuf, state: &TrialState) -> Result<(), String> {
    if let Some(parent) = path.parent() {
        fs::create_dir_all(parent)
            .map_err(|err| format!("failed to create server trial dir: {err}"))?;
    }
    let content = serde_json::to_string(state)
        .map_err(|err| format!("failed to encode server trial state: {err}"))?;
    fs::write(path, content).map_err(|err| format!("failed to write server trial state: {err}"))
}

fn inspect_trial_status(app: &tauri::AppHandle) -> TrialStatus {
    let state_path = match trial_state_path(app) {
        Ok(path) => path,
        Err(err) => {
            return TrialStatus {
                valid: false,
                message: format!("试用校验失败：{err}"),
                expires_at: None,
                remaining_seconds: 0,
            }
        }
    };

    let now = match now_seconds() {
        Ok(value) => value,
        Err(err) => {
            return TrialStatus {
                valid: false,
                message: format!("试用校验失败：{err}"),
                expires_at: None,
                remaining_seconds: 0,
            }
        }
    };
    let current_version = current_app_version(app);

    if !state_path.exists() {
        return TrialStatus {
            valid: true,
            message: "试用授权初始化中".to_string(),
            expires_at: Some(now + TRIAL_DURATION_SECONDS),
            remaining_seconds: TRIAL_DURATION_SECONDS,
        };
    }

    let mut state = match fs::read_to_string(&state_path)
        .map_err(|err| format!("failed to read server trial state: {err}"))
        .and_then(|content| {
            serde_json::from_str::<TrialState>(&content)
                .map_err(|err| format!("failed to parse server trial state: {err}"))
        }) {
        Ok(state) => state,
        Err(err) => {
            return TrialStatus {
                valid: false,
                message: format!("试用状态损坏：{err}"),
                expires_at: None,
                remaining_seconds: 0,
            }
        }
    };

    let mut state_changed = false;

    if let Some(reason) = trial_reset_reason(&state, &current_version) {
        println!("Resetting trial state: {reason}");
        reset_trial_state(&mut state, &current_version, now);
        state_changed = true;
    }

    if now + ROLLBACK_LEEWAY_SECONDS < state.last_seen_at {
        return TrialStatus {
            valid: false,
            message: "检测到系统时间被回拨，试用已失效".to_string(),
            expires_at: Some(state.first_seen_at + TRIAL_DURATION_SECONDS),
            remaining_seconds: 0,
        };
    }

    let expires_at = state.first_seen_at + TRIAL_DURATION_SECONDS;
    if now >= expires_at {
        return TrialStatus {
            valid: false,
            message: "试用已过期，请联系供应商".to_string(),
            expires_at: Some(expires_at),
            remaining_seconds: 0,
        };
    }

    if sync_trial_version(&mut state, &current_version) {
        state_changed = true;
    }

    if state_changed {
        if let Err(err) = write_trial_state(&state_path, &state) {
            return TrialStatus {
                valid: false,
                message: format!("试用状态写入失败：{err}"),
                expires_at: Some(expires_at),
                remaining_seconds: 0,
            };
        }
    }

    let remaining_seconds = expires_at.saturating_sub(now);
    TrialStatus {
        valid: true,
        message: format!("试用剩余 {}", format_remaining_seconds(remaining_seconds)),
        expires_at: Some(expires_at),
        remaining_seconds,
    }
}

// Closing the sole writer requests shutdown even when the parent disappears.
// Never use a process name or a listening port as proof of ownership.
fn stop_backend(app_state: &AppState) {
    let mut slot = app_state.backend_process.lock().unwrap_or_else(|e| e.into_inner());
    let Some(mut child) = slot.take() else { return };
    drop(child.stdin.take());
    let deadline = Instant::now() + BACKEND_STOP_TIMEOUT;
    loop {
        match child.try_wait() {
            Ok(Some(_)) => break,
            Ok(None) if Instant::now() < deadline => {
                std::thread::sleep(Duration::from_millis(40));
            }
            _ => {
                if let Err(err) = child.kill() {
                    eprintln!("Backend {} stop failed: {err}", child.id());
                }
                break;
            }
        }
    }
    #[cfg(target_os = "windows")]
    if let Some(job) = app_state.backend_job.lock().unwrap_or_else(|e| e.into_inner()).take() {
        unsafe { windows_sys::Win32::Foundation::CloseHandle(job as _); }
    }
    let _ = child.try_wait();
}

#[cfg(target_os = "windows")]
fn attach_kill_on_close_job(child: &Child) -> Option<usize> {
    use std::os::windows::io::AsRawHandle;
    use windows_sys::Win32::System::JobObjects::{
        AssignProcessToJobObject, CreateJobObjectW, JobObjectExtendedLimitInformation,
        SetInformationJobObject, JOBOBJECT_EXTENDED_LIMIT_INFORMATION,
        JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE,
    };
    use windows_sys::Win32::Foundation::CloseHandle;

    unsafe {
        let job = CreateJobObjectW(std::ptr::null(), std::ptr::null());
        if job.is_null() {
            return None;
        }
        let mut info: JOBOBJECT_EXTENDED_LIMIT_INFORMATION = std::mem::zeroed();
        info.BasicLimitInformation.LimitFlags = JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE;
        let configured = SetInformationJobObject(
            job,
            JobObjectExtendedLimitInformation,
            &info as *const _ as *const std::ffi::c_void,
            std::mem::size_of::<JOBOBJECT_EXTENDED_LIMIT_INFORMATION>() as u32,
        );
        if configured == 0 || AssignProcessToJobObject(job, child.as_raw_handle() as _) == 0 {
            CloseHandle(job);
            return None;
        }
        Some(job as usize)
    }
}

#[cfg(not(target_os = "windows"))]
fn attach_kill_on_close_job(_child: &Child) -> Option<usize> {
    None
}

#[tauri::command]
fn get_backend_port(state: tauri::State<AppState>) -> Result<u16, String> {
    let raw = fs::read_to_string(&state.port_file)
        .map_err(|err| format!("failed to read backend port file: {err}"))?;

    parse_backend_port(&raw)
}

#[tauri::command]
fn get_trial_status(app: tauri::AppHandle) -> TrialStatus {
    inspect_trial_status(&app)
}

fn main() {
    tauri::Builder::default()
        // 单实例互斥：重复打开时不再启动新实例，只把已运行的窗口调到前台。
        // 必须最先注册，保证第二个实例在 setup 之前就退出。
        .plugin(tauri_plugin_single_instance::init(|app, _args, _cwd| {
            if let Some(window) = app.webview_windows().values().next() {
                let _ = window.unminimize();
                let _ = window.show();
                let _ = window.set_focus();
            }
        }))
        .plugin(tauri_plugin_shell::init())
        .invoke_handler(tauri::generate_handler![get_backend_port, get_trial_status])
        .setup(|app| {
            let data_dir = resolve_shared_data_dir(&app.handle())
                .expect("failed to get shared app data dir");
            let port_file = data_dir.join("backend-port.txt");
            let app_state = AppState {
                backend_process: Mutex::new(None),
                port_file: port_file.clone(),
                backend_job: Mutex::new(None),
            };

            #[cfg(not(debug_assertions))]
            {
                let app_version = app.package_info().version.to_string();
                let trial_status = inspect_trial_status(&app.handle());
                if trial_status.valid {
                    let resource_dir = resolve_resource_dir(app.path().resource_dir().ok())
                        .map_err(|err| -> Box<dyn std::error::Error> { err.into() })?;
                    let backend_path = resource_dir.join(backend_binary_name());

                    std::fs::create_dir_all(&data_dir).expect("failed to create data directory");
                    // The backend binds this port before opening the database.
                    // Fail closed if a previous instance still owns it.
                    TcpListener::bind(("0.0.0.0", DEVICE_TCP_PORT)).map_err(|err| {
                        std::io::Error::new(err.kind(), format!("设备端口 38400 不可用，请检查旧服务端是否已退出。{err}"))
                    })?;

                    let mut cmd = Command::new(&backend_path);
                    cmd.stdin(Stdio::piped())
                        .env("BOERLAN_PARENT_PIPE", "1")
                        .current_dir(&resource_dir)
                        .env("APP_VERSION", &app_version)
                        .env("DATA_DIR", &data_dir)
                        .env("PORT_FILE", &port_file);

                    #[cfg(target_os = "windows")]
                    cmd.creation_flags(CREATE_NO_WINDOW);

                    match cmd.spawn() {
                        Ok(child) => {
                            println!("Backend started with PID: {}", child.id());
                            *app_state.backend_job.lock().unwrap() =
                                attach_kill_on_close_job(&child);
                            *app_state.backend_process.lock().unwrap() = Some(child);
                        }
                        Err(e) => {
                            eprintln!("Failed to start backend: {}", e);
                            return Err(Box::new(e).into());
                        }
                    }
                } else {
                    eprintln!(
                        "Trial check blocked backend startup: {}",
                        trial_status.message
                    );
                }
            }

            #[cfg(debug_assertions)]
            {
                println!(
                    "Development mode: backend is expected to be started by beforeDevCommand (npm run dev:stack)"
                );
            }

            app.manage(app_state);
            Ok(())
        })
        .on_window_event(|window, event| {
            if window.label() == "main" && matches!(event,
                tauri::WindowEvent::CloseRequested { .. } | tauri::WindowEvent::Destroyed
            ) {
                if let Some(state) = window.try_state::<AppState>() {
                    stop_backend(&state);
                }
                if matches!(event, tauri::WindowEvent::CloseRequested { .. }) {
                    window.app_handle().exit(0);
                }
            }
        })
        .build(tauri::generate_context!())
        .expect("error while building tauri application")
        .run(|app, event| {
            if matches!(event, tauri::RunEvent::ExitRequested { .. } | tauri::RunEvent::Exit) {
                if let Some(app_state) = app.try_state::<AppState>() {
                    stop_backend(&app_state);
                }
            }
        });
}
