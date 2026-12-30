package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"boer-lan-server/internal/api"
	"boer-lan-server/internal/service"
	"boer-lan-server/pkg/utils"
	"github.com/gin-gonic/gin"
)

// Opt-in because the fixture and indexes require several hundred MB.
func TestFieldLoad(t *testing.T) {
	if os.Getenv("LESHAN_LOAD") != "1" {
		t.Skip("set LESHAN_LOAD=1 for TCP and SQLite integration test")
	}
	oldConfig, oldDB, secret, expire := config, db, utils.JWTSecret, utils.JWTExpire
	defer func() { config, db, utils.JWTSecret, utils.JWTExpire = oldConfig, oldDB, secret, expire }()
	t.Setenv("DB_PATH", filepath.Join(t.TempDir(), "field.db"))
	config = defaultConfig()
	initDB()
	defer closeDatabase(db)
	utils.JWTSecret, utils.JWTExpire = "fixture", 1
	token, err := utils.GenerateToken(1, "admin", "admin")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`WITH RECURSIVE seq(n) AS (VALUES(1) UNION ALL SELECT n+1 FROM seq WHERE n<1300000)
 INSERT INTO production_records(device_id,pattern_id,pattern_name,pieces,record_date)
 SELECT 1+n%44,1+n%10,'sample',1,date('now',printf('-%d day',n%365)) FROM seq`).Error; err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := service.NewTCPServer(db)
	srv.StartWithListener(ln)
	defer srv.Stop()
	r := gin.New()
	api.SetupRouter(r, db, "fixture", 1, 8088, nil, srv.ConnectionManager())
	web := httptest.NewServer(r)
	defer web.Close()
	httpClient := web.Client()
	httpClient.Timeout = 10 * time.Second
	var clients []net.Conn
	defer func() {
		for _, c := range clients {
			c.Close()
		}
	}()
	needle := func(v uint32) []byte {
		data := make([]byte, 4)
		binary.BigEndian.PutUint32(data, v)
		return service.BuildPacket(&service.Packet{ParamType: service.PTNeedleCount, ParamNo: service.PNNeedleCount, Data: data})
	}
	bad := needle(999999)
	bad[len(bad)-1] ^= 1
	short, oversize := needle(999999), needle(999999)
	binary.BigEndian.PutUint32(short[19:23], 1)
	binary.BigEndian.PutUint32(oversize[19:23], 0xffffffff)
	write := func(c net.Conn, p []byte) {
		if err := c.SetWriteDeadline(time.Now().Add(2 * time.Second)); err != nil {
			t.Fatal(err)
		}
		if _, err := c.Write(p); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Exec("INSERT INTO patterns(id,name,file_name,file_size) VALUES(101,'test','test.ntp',128)").Error; err != nil {
		t.Fatal(err)
	}
	expectedTasks := int64(0)
	for _, n := range []int{44, 60, 100} {
		for len(clients) < n {
			c, err := net.DialTimeout("tcp", ln.Addr().String(), time.Second)
			if err != nil {
				t.Fatal(err)
			}
			clients = append(clients, c)
			if len(clients) != 6 {
				go io.Copy(io.Discard, c)
			} // device 6 never reads responses
			if _, err = c.Write(service.BuildPacket(&service.Packet{ParamType: service.PTMainboardSN, ParamNo: service.PNMainboardSN, Data: []byte(fmt.Sprintf("CNC14ZKBCN3717%05d", len(clients)))})); err != nil {
				t.Fatal(err)
			}
		}
		deadline := time.Now().Add(15 * time.Second)
		for len(srv.ConnectionManager().GetAll()) < n && time.Now().Before(deadline) {
			time.Sleep(30 * time.Millisecond)
		}
		if got := len(srv.ConnectionManager().GetAll()); got != n {
			t.Fatalf("bound %d of %d", got, n)
		}
		if n == 44 {
			ctx, cancel := context.WithCancel(context.Background())
			finished := make(chan struct{})
			go func() { defer close(finished); service.BackfillProductionDerivedData(db.WithContext(ctx)) }()
			defer func() { cancel(); <-finished }()
		}
		var ids []uint
		if err := db.Table("devices").Where("deleted_at IS NULL").Pluck("id", &ids).Error; err != nil || len(ids) != n {
			t.Fatalf("target count=%d err=%v", len(ids), err)
		}
		payload, _ := json.Marshal(map[string]interface{}{"deviceIds": ids, "patternIds": []int{101}})
		times := map[string][]time.Duration{}
		var mu sync.Mutex
		for i := 0; i < 20; i++ {
			if i%5 == 2 {
				// Same mainboard takes over the existing live connection.
				replacement, err := net.DialTimeout("tcp", ln.Addr().String(), time.Second)
				if err != nil {
					t.Fatal(err)
				}
				go io.Copy(io.Discard, replacement)
				old := clients[0]
				clients[0] = replacement
				if _, err = replacement.Write(service.BuildPacket(&service.Packet{ParamType: service.PTMainboardSN, ParamNo: service.PNMainboardSN, Data: []byte("CNC14ZKBCN371700001")})); err != nil {
					t.Fatal(err)
				}
				old.Close()
			}
			for j, c := range clients {
				tick := needle(uint32(n*10000 + i*100 + j))
				switch j {
				case 0:
					write(c, bytes.Repeat(bad, 10))
				case 1:
					write(c, short)
				case 2:
					write(c, oversize)
				case 3:
					write(c, bytes.Repeat([]byte{0xff}, 40))
				case 4:
					write(c, tick[:11])
					time.Sleep(time.Millisecond)
					write(c, tick[11:])
					continue
				case 5:
					write(c, append(needle(1), tick...))
					continue
				}
				write(c, tick)
			}
			var wg sync.WaitGroup
			if i == 1 {
				expectedTasks += int64(n)
				wg.Add(1)
				go func() {
					defer wg.Done()
					req := mustRequest(t, "POST", web.URL+"/api/pattern/batch-download", bytes.NewReader(payload))
					req.Header.Set("Authorization", "Bearer "+token)
					req.Header.Set("Content-Type", "application/json")
					resp, err := httpClient.Do(req)
					if err != nil {
						t.Error(err)
						return
					}
					defer resp.Body.Close()
					if resp.StatusCode != 200 {
						body, _ := io.ReadAll(resp.Body)
						t.Errorf("enqueue %s", body)
					}
				}()
			}
			for _, route := range []string{"pattern/log", "pattern/queue?page=1", "healthz", "readyz", "auth/login", "system/stats", "system/logs", "device/list?pageSize=2000", "device/groups", "statistics/home", "statistics/dashboard", "statistics/production-trend"} {
				wg.Add(1)
				go func(path string) {
					defer wg.Done()

					req := mustRequest(t, "GET", web.URL+"/api/"+path, nil)
					if path == "auth/login" {
						req = mustRequest(t, "POST", web.URL+"/api/"+path, strings.NewReader(`{"username":"admin","password":"admin123","clientVersion":"1.0.41"}`))
					}
					req.Header.Set("Authorization", "Bearer "+token)
					started := time.Now()
					resp, err := httpClient.Do(req)
					if err != nil {
						t.Errorf("%s: %v", path, err)
						return
					}
					body, err := io.ReadAll(resp.Body)
					resp.Body.Close()
					if err != nil {
						t.Error(err)
						return
					}
					d := time.Since(started)
					var result struct {
						Code int
						Data struct{ DeviceCount, TotalDevices, Total, TotalPieces, ScopeDeviceCount int }
					}
					if resp.StatusCode != 200 {
						t.Errorf("%s status %d: %.160s", path, resp.StatusCode, string(body))
						return
					}
					if path == "statistics/dashboard" {
						if json.Unmarshal(body, &result) != nil || result.Code != 0 || result.Data.TotalPieces != 1300000 || result.Data.ScopeDeviceCount != n {
							t.Errorf("dashboard data incorrect %.200s", body)
						}
					}
					if path == "system/stats" || path == "statistics/home" || strings.HasPrefix(path, "device/list") {
						if json.Unmarshal(body, &result) != nil || result.Code != 0 || result.Data.DeviceCount+result.Data.TotalDevices+result.Data.Total != n {
							t.Errorf("incorrect %s response %.150s", path, string(body))
						}
					}
					mu.Lock()
					times[path] = append(times[path], d)
					mu.Unlock()
				}(route)
			}
			wg.Wait()
			if len(srv.ConnectionManager().GetAll()) != n && i == 19 {
				t.Errorf("lost device during reconnect, expected %d", n)
			}
		}
		deadline = time.Now().Add(5 * time.Second)
		for {
			var count int64
			if err := db.Raw("SELECT COUNT(*) FROM devices WHERE needle_count_value = ? + CAST(substr(mainboard_sn,-5) AS INTEGER) - 1", n*10000+1900).Scan(&count).Error; err != nil {
				t.Fatal(err)
			}
			if int(count) == n {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("correct per-device telemetry %d/%d", count, n)
			}
			time.Sleep(50 * time.Millisecond)
		}
		// Bad-only burst after persistence must not replace any valid value.
		for _, c := range clients {
			write(c, bad)
		}
		time.Sleep(1200 * time.Millisecond)
		var rejected int64
		if err := db.Raw("SELECT COUNT(*) FROM devices WHERE needle_count_value=999999").Scan(&rejected).Error; err != nil || rejected != 0 {
			t.Fatalf("bad frames persisted %d err=%v", rejected, err)
		}
		var history int64
		if err := db.Table("transfer_history").Where("direction='download'").Count(&history).Error; err != nil || history != expectedTasks {
			t.Fatalf("history=%d expected=%d err=%v", history, expectedTasks, err)
		}
		t.Logf("devices=%d final_values=%d crc_rejected_check=pass", n, n)
		for _, name := range []string{"salary", "process", "duration", "alarm"} {
			end := time.Now()
			path := "/api/statistics/" + name + "?startDate=" + end.AddDate(0, 0, -29).Format("2006-01-02") + "&endDate=" + end.Format("2006-01-02") + "&page=1&pageSize=10"
			req := mustRequest(t, "GET", web.URL+path, nil)
			req.Header.Set("Authorization", "Bearer "+token)
			resp, err := httpClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			body, err := io.ReadAll(resp.Body)
			resp.Body.Close()
			var data struct {
				Code int
				Data json.RawMessage
			}
			if err != nil || resp.StatusCode != 200 || json.Unmarshal(body, &data) != nil || data.Code != 0 || len(data.Data) == 0 {
				t.Errorf("%s: %.150s", name, body)
			}
			t.Logf("devices=%d report=%s elapsed=%s", n, name, time.Since(end))
		}
		if n == 44 {
			// Unlike the burst test, also cross the short cache windows between polls.
			for _, scope := range []string{"", "?deviceId=1", "?deviceIds=1,2", ""} {
				time.Sleep(5 * time.Second)
				req := mustRequest(t, "GET", web.URL+"/api/statistics/dashboard"+scope, nil)
				req.Header.Set("Authorization", "Bearer "+token)
				start := time.Now()
				resp, err := httpClient.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				body, err := io.ReadAll(resp.Body)
				resp.Body.Close()
				var payload struct{ Data struct{ TotalPieces int } }
				expected := 1300000
				if scope == "?deviceId=1" {
					expected = 1300000 / 44
				}
				if scope == "?deviceIds=1,2" {
					expected = 2*(1300000/44) + 1
				}
				if err != nil || resp.StatusCode != 200 || json.Unmarshal(body, &payload) != nil || payload.Data.TotalPieces != expected {
					t.Errorf("scope %q expected %d got %.200s", scope, expected, body)
				}
				t.Logf("devices=%d poll=%q elapsed=%s pieces=%d", n, scope, time.Since(start), payload.Data.TotalPieces)
			}
		}
		for route, ds := range times {
			sort.Slice(ds, func(i, j int) bool { return ds[i] < ds[j] })
			t.Logf("devices=%d route=%s median=%s p95=%s max=%s", n, route, ds[len(ds)/2], ds[(len(ds)*95+99)/100-1], ds[len(ds)-1])
		}
	}
}
func mustRequest(t *testing.T, method, url string, body io.Reader) *http.Request {
	t.Helper()
	req, err := http.NewRequest(method, url, body)
	if err != nil {
		panic(err)
	}
	return req
}
