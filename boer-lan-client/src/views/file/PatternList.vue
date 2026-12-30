<template>
  <div class="page-container">
    <div class="pattern-layout">
      <aside class="pattern-side">
        <device-tree-panel
          v-model="deviceFilter"
          :checkable-devices="true"
          :checked-device-ids="selectedPatternDeviceIds"
          @change="handleDeviceTreeChange"
          @device-check-change="handleDeviceTreeCheckedDevicesChange"
          @device-name-click="handleDeviceNameClick"
        />
      </aside>
      <section class="pattern-main">
        <div v-if="canServerPatterns" class="search-bar pattern-search-bar">
          <el-form :inline="true" :model="searchForm" class="pattern-search-form">
            <el-form-item :label="$t('file.fileName')">
              <el-input
                v-model="searchForm.keyword"
                :placeholder="$t('common.search')"
                clearable
                @keyup.enter.native="handleSearch"
              />
            </el-form-item>
            <el-form-item label="花型类型">
              <el-select
                v-model="searchForm.patternType"
                placeholder="全部类型"
                clearable
                filterable
              >
                <el-option
                  v-for="item in patternTypeOptions"
                  :key="item"
                  :label="item"
                  :value="item"
                />
              </el-select>
            </el-form-item>
            <el-form-item label="订单编号">
              <el-input
                v-model="searchForm.orderNo"
                placeholder="支持模糊查询"
                clearable
                @keyup.enter.native="handleSearch"
              />
            </el-form-item>
            <el-form-item label="上传时间">
              <el-date-picker
                v-model="searchForm.dateRange"
                class="pattern-date-range"
                type="daterange"
                range-separator="至"
                start-placeholder="开始日期"
                end-placeholder="结束日期"
                value-format="yyyy-MM-dd"
              />
            </el-form-item>
            <el-form-item>
              <el-button type="primary" icon="el-icon-search" @click="handleSearch">
                {{ $t('common.search') }}
              </el-button>
              <el-button icon="el-icon-refresh" @click="handleReset">
                {{ $t('common.reset') }}
              </el-button>
            </el-form-item>
          </el-form>
        </div>

        <el-card v-if="canServerPatterns" ref="serverPatternSection" shadow="never" class="card page-table-card">
          <div class="section-title">
            <div>
              <h3>服务器花型文件</h3>
              <p>用于上传、编辑、预览和批量下发服务器中的花型文件。</p>
            </div>
          </div>

          <div class="table-actions flex-between server-pattern-actions">
            <div class="action-group server-pattern-actions__group">
              <el-button type="primary" icon="el-icon-plus" @click="openUploadDialog">
                添加文件
              </el-button>
              <el-button
                icon="el-icon-edit-outline"
                :disabled="selectedRows.length !== 1"
                @click="openEditDialog(selectedRows[0])"
              >
                修改文件
              </el-button>
              <el-button
                icon="el-icon-edit"
                :disabled="!selectedRows.length"
                @click="openBatchEditDialog"
              >
                批量修改
              </el-button>
              <el-button
                type="success"
                icon="el-icon-download"
                :disabled="!selectedRows.length"
                @click="handleBatchDownload"
              >
                {{ $t('file.batchDownload') }}
              </el-button>
              <el-button
                icon="el-icon-folder-opened"
                :loading="localDownloadingAll"
                :disabled="loading || pagination.total === 0"
                @click="handleDownloadAllToLocal"
              >
                全部下载到本地
              </el-button>
              <el-button v-if="canDevicePatterns" icon="el-icon-upload" @click="openDeviceFileDialog">
                定位设备文件模块
              </el-button>
              <el-button
                type="danger"
                icon="el-icon-delete"
                :disabled="!selectedRows.length"
                @click="handleBatchDelete"
              >
                批量删除
              </el-button>
            </div>
            <div>
              <el-button icon="el-icon-refresh" circle @click="fetchData" />
            </div>
          </div>

          <el-table
            ref="serverTableRef"
            v-loading="loading"
            :data="tableData"
            border
            :height="serverTableHeight"
            empty-text="暂无数据"
            @selection-change="handleSelectionChange"
          >
            <el-table-column type="selection" width="50" align="center" />
            <el-table-column type="index" label="序号" width="60" align="center" />
            <el-table-column prop="name" :label="$t('file.fileName')" min-width="180">
              <template slot-scope="scope">
                <i class="el-icon-document" style="margin-right: 5px; color: #409EFF;"></i>
                {{ scope.row.name }}
              </template>
            </el-table-column>
            <el-table-column prop="patternType" label="花型类型" width="130"  show-overflow-tooltip />
            <el-table-column prop="stitches" label="针数" width="100"  show-overflow-tooltip />
            <el-table-column prop="size" :label="$t('file.fileSize')" width="110"  show-overflow-tooltip />
            <el-table-column prop="unitPrice" label="工价" width="110" align="right">
              <template slot-scope="scope">
                {{ formatPrice(scope.row.unitPrice) }}
              </template>
            </el-table-column>
            <el-table-column prop="orderNo" label="订单编号" min-width="140"  show-overflow-tooltip />
            <el-table-column prop="uploadTime" :label="$t('file.uploadTime')" width="170"  show-overflow-tooltip />
            <el-table-column
              :label="$t('common.operation')"
              width="340"
              align="center"
              fixed="right"
              class-name="server-pattern-operation-column"
            >
              <template slot-scope="scope">
                <el-button type="text" size="small" @click="handlePreview(scope.row)">
                  预览
                </el-button>
                <el-button type="text" size="small" @click="openEditDialog(scope.row)">
                  编辑
                </el-button>
                <el-button
                  type="text"
                  size="small"
                  :loading="localDownloadingIds.includes(scope.row.id)"
                  @click="handleLocalDownload(scope.row)"
                >
                  下载到本地
                </el-button>
                <el-button type="text" size="small" @click="handleDownload(scope.row)">
                  下发
                </el-button>
                <el-button type="text" size="small" class="danger-text" @click="handleDelete(scope.row)">
                  {{ $t('common.delete') }}
                </el-button>
              </template>
            </el-table-column>
          </el-table>

          <el-pagination
            :current-page="pagination.page"
            :page-size="pagination.pageSize"
            :total="pagination.total"
            :page-sizes="[10, 20, 50, 100]"
            layout="total, sizes, prev, pager, next, jumper"
            @size-change="handleSizeChange"
            @current-change="handlePageChange"
          />
        </el-card>

        <el-card v-if="canDevicePatterns" ref="deviceFileSection" shadow="never" class="card device-file-card page-table-card">
          <div class="section-title">
            <div>
              <h3>设备花型文件</h3>
              <p>点击设备名称获取该设备的最新花型列表。最后成功更新时间：{{ deviceFilesLastUpdatedAt || '尚未获取' }}</p>
            </div>
          </div>

          <div class="device-file-toolbar">
            <el-select
              v-model="deviceFileQuery.deviceId"
              :placeholder="selectedPatternDeviceIds.length ? '请选择设备' : '请先勾选左侧设备'"
              filterable
              :disabled="!selectedPatternDeviceIds.length"
              style="width: 220px;"

            >
              <el-option
                v-for="item in selectedDeviceFileOptions"
                :key="item.id"
                :label="item.name"
                :value="item.id"
                @click.native="handleDeviceNameClick({ deviceId: item.id })"
              />
            </el-select>
            <el-input
              v-model.trim="deviceFileQuery.keyword"
              placeholder="文件名/订单号"
              clearable
              style="width: 180px;"
              @keyup.enter.native="handleDeviceFileSearch"
            />
            <el-select
              v-model="deviceFileQuery.patternType"
              placeholder="花型类型"
              clearable
              filterable
              style="width: 160px;"
              @change="handleDeviceFileSearch"
            >
              <el-option
                v-for="item in patternTypeOptions"
                :key="item"
                :label="item"
                :value="item"
              />
            </el-select>
            <el-button type="primary" icon="el-icon-search" @click="handleDeviceFileSearch">
              查询
            </el-button>
            <el-button icon="el-icon-refresh" @click="resetDeviceFileSearch">
              重置
            </el-button>
          </div>

          <div class="device-file-actions">
            <el-button
              type="primary"
              icon="el-icon-upload2"
              :disabled="!deviceFileSelectedRows.length"
              :loading="uploadingFromDevice"
              @click="handleUploadFromDevice"
            >
              上传选中文件到服务器
            </el-button>
            <el-button icon="el-icon-tickets" @click="openUploadQueueDialog">
              查看上传队列
            </el-button>
          </div>

          <el-table
            ref="deviceFileTableRef"
            v-loading="deviceFileLoading"
            :data="deviceFileList"
            border
            :height="deviceFileTableHeight"
            empty-text="暂无数据"
            @selection-change="handleDeviceFileSelectionChange"
          >
            <el-table-column type="selection" width="48" align="center" />
            <el-table-column type="index" label="序号" width="60" align="center" />
            <el-table-column prop="deviceName" label="设备" min-width="150"  show-overflow-tooltip />
            <el-table-column prop="fileName" label="设备文件名" min-width="180"  show-overflow-tooltip />
            <el-table-column prop="patternName" label="花型名称" min-width="160">
              <template slot-scope="scope">
                <span>{{ scope.row.patternName || scope.row.fileName || '-' }}</span>
                <el-tag
                  v-if="scope.row.matchedServerPattern"
                  size="mini"
                  type="success"
                  effect="plain"
                  class="pattern-match-tag"
                >
                  已匹配
                </el-tag>
              </template>
            </el-table-column>
            <el-table-column prop="patternType" label="花型类型" width="130"  show-overflow-tooltip />
            <el-table-column prop="stitches" label="针数" width="100"  show-overflow-tooltip />
            <el-table-column prop="size" label="文件大小" width="100"  show-overflow-tooltip />
            <el-table-column prop="orderNo" label="订单号" min-width="130"  show-overflow-tooltip />
            <el-table-column prop="updateTime" label="更新时间" width="170"  show-overflow-tooltip />
            <el-table-column label="操作" width="90" align="center" fixed="right">
              <template slot-scope="scope">
                <el-button
                  type="text"
                  size="small"
                  class="danger-text"
                  @click="handleDeleteDeviceFile(scope.row)"
                >
                  删除
                </el-button>
              </template>
            </el-table-column>
          </el-table>

          <el-pagination
            :current-page="deviceFilePagination.page"
            :page-size="deviceFilePagination.pageSize"
            :total="deviceFilePagination.total"
            :page-sizes="[10, 20, 50, 100]"
            layout="total, sizes, prev, pager, next, jumper"
            @size-change="handleDeviceFileSizeChange"
            @current-change="handleDeviceFilePageChange"
          />
        </el-card>
      </section>
    </div>

    <el-dialog
      append-to-body
      title="添加花型文件"
      :visible.sync="showUploadDialog"
      width="820px"
      @closed="resetUploadDialog"
     :close-on-click-modal="false" :close-on-press-escape="false">
      <el-form :model="uploadForm" label-width="90px">
        <el-form-item label="花型名称">
          <el-input v-model.trim="uploadForm.name" placeholder="默认使用文件名" />
        </el-form-item>
        <el-form-item label="花型类型">
          <div class="inline-field-row">
            <el-select
              v-model="uploadForm.patternType"
              filterable
              allow-create
              default-first-option
              clearable
              placeholder="可输入新类型"
            >
              <el-option
                v-for="item in patternTypeOptions"
                :key="item"
                :label="item"
                :value="item"
              />
            </el-select>
            <el-button icon="el-icon-plus" @click="openQuickCreateDialog('patternType')">
              新增
            </el-button>
          </div>
        </el-form-item>
        <el-form-item label="花型针数">
          <el-input-number
            v-model="uploadForm.stitches"
            :max="2147483647" :precision="0"
            :step="1"
            :min="0"
            controls-position="right"
            style="width: 100%;"
          />
        </el-form-item>
        <el-form-item label="工价">
          <el-input-number
            v-model="uploadForm.unitPrice"
            :max="999999999.999" :precision="3"
            :step="0.001"
            :min="0"
            controls-position="right"
            style="width: 100%;"
          />
        </el-form-item>
        <el-form-item label="订单编号">
          <div class="inline-field-row">
            <el-select
              v-model="uploadForm.orderNo"
              filterable
              clearable
              placeholder="请选择订单编号"
            >
              <el-option
                v-for="item in orderNoOptions"
                :key="item"
                :label="item"
                :value="item"
              />
            </el-select>
            <el-button icon="el-icon-plus" @click="openQuickCreateDialog('orderNo')">
              新增
            </el-button>
          </div>
        </el-form-item>
      </el-form>

      <el-upload
        ref="uploadRef"
        class="upload-area"
        drag
        multiple
        action="#"
        :auto-upload="false"
        :file-list="uploadFileList"
        :show-file-list="false"
        :on-change="handleFileChange"
        :on-remove="handleFileRemove"
        :accept="supportedPatternFileExtensions.join(',')"
      >
        <i class="el-icon-upload"></i>
        <div class="el-upload__text">将花型文件拖到此处，或<em>点击上传</em></div>
        <div class="el-upload__tip" slot="tip">支持 .SLW, .XDG, .NSP, .NTP, .MTP, .SDT, .VDT 格式</div>
      </el-upload>

      <div v-if="uploadFileList.length" class="upload-file-list">
        <div class="upload-file-list__header">
          <span>文件列表</span>
          <span>点击文件行可编辑对应花型信息</span>
        </div>
        <el-table
          :data="uploadFileList"
          border
          size="small"
          max-height="220"
          highlight-current-row
          :row-class-name="getUploadFileRowClass"
          @row-click="selectUploadFile"
        >
          <el-table-column type="index" label="序号" width="54" align="center" />
          <el-table-column label="文件名" min-width="180" show-overflow-tooltip>
            <template slot-scope="scope">
              <span>{{ getUploadFileName(scope.row) }}</span>
              <el-tag
                v-if="scope.row.uid === activeUploadFileUid"
                size="mini"
                type="primary"
                effect="plain"
                class="upload-file-active-tag"
              >
                当前
              </el-tag>
            </template>
          </el-table-column>
          <el-table-column label="花型名称" min-width="160" show-overflow-tooltip>
            <template slot-scope="scope">
              {{ getUploadFileDisplayValue(scope.row, 'name') || getUploadFileName(scope.row) }}
            </template>
          </el-table-column>
          <el-table-column label="花型类型" width="120" show-overflow-tooltip>
            <template slot-scope="scope">
              {{ getUploadFileDisplayValue(scope.row, 'patternType') || '-' }}
            </template>
          </el-table-column>
          <el-table-column label="针数" width="90" align="right">
            <template slot-scope="scope">
              {{ formatUploadOptionalNumber(getUploadFileDisplayValue(scope.row, 'stitches')) }}
            </template>
          </el-table-column>
          <el-table-column label="工价" width="90" align="right">
            <template slot-scope="scope">
              {{ formatUploadOptionalNumber(getUploadFileDisplayValue(scope.row, 'unitPrice'), 3) }}
            </template>
          </el-table-column>
          <el-table-column label="订单编号" width="120" show-overflow-tooltip>
            <template slot-scope="scope">
              {{ getUploadFileDisplayValue(scope.row, 'orderNo') || '-' }}
            </template>
          </el-table-column>
          <el-table-column label="操作" width="70" align="center">
            <template slot-scope="scope">
              <el-button type="text" size="small" class="danger-text" @click.stop="removeUploadFile(scope.row)">
                删除
              </el-button>
            </template>
          </el-table-column>
        </el-table>
      </div>
      <span slot="footer" class="dialog-footer">
        <el-button @click="showUploadDialog = false">{{ $t('common.cancel') }}</el-button>
        <el-button type="primary" :loading="uploading" @click="handleUpload">
          保存
        </el-button>
      </span>
    </el-dialog>

    <el-dialog
      append-to-body
      title="修改花型文件"
      :visible.sync="showEditDialog"
      width="520px"
     :close-on-click-modal="false" :close-on-press-escape="false">
      <el-form :model="editForm" label-width="90px">
        <el-form-item label="花型名称">
          <el-input v-model.trim="editForm.name" />
        </el-form-item>
        <el-form-item label="花型类型">
          <div class="inline-field-row">
            <el-select
              v-model="editForm.patternType"
              filterable
              allow-create
              default-first-option
              clearable
              placeholder="可输入新类型"
            >
              <el-option
                v-for="item in patternTypeOptions"
                :key="item"
                :label="item"
                :value="item"
              />
            </el-select>
            <el-button icon="el-icon-plus" @click="openQuickCreateDialog('patternType')">
              新增
            </el-button>
          </div>
        </el-form-item>
        <el-form-item label="花型针数">
          <el-input-number
            v-model="editForm.stitches"
            :max="2147483647" :precision="0"
            :step="1"
            :min="0"
            controls-position="right"
            style="width: 100%;"
          />
        </el-form-item>
        <el-form-item label="工价">
          <el-input-number
            v-model="editForm.unitPrice"
            :max="999999999.999" :precision="3"
            :step="0.001"
            :min="0"
            controls-position="right"
            style="width: 100%;"
          />
        </el-form-item>
        <el-form-item label="订单编号">
          <div class="inline-field-row">
            <el-select
              v-model="editForm.orderNo"
              filterable
              clearable
              placeholder="请选择订单编号"
            >
              <el-option
                v-for="item in orderNoOptions"
                :key="item"
                :label="item"
                :value="item"
              />
            </el-select>
            <el-button icon="el-icon-plus" @click="openQuickCreateDialog('orderNo')">
              新增
            </el-button>
          </div>
        </el-form-item>
      </el-form>
      <span slot="footer" class="dialog-footer">
        <el-button @click="showEditDialog = false">{{ $t('common.cancel') }}</el-button>
        <el-button type="primary" :loading="savingEdit" @click="submitEdit">保存</el-button>
      </span>
    </el-dialog>

    <el-dialog
      append-to-body
      title="批量修改"
      :visible.sync="showBatchEditDialog"
      width="560px"
     :close-on-click-modal="false" :close-on-press-escape="false">
      <el-form :model="batchEditForm" label-width="100px">
        <el-form-item>
          <div class="batch-tip">
            已选择 {{ selectedRows.length }} 条花型，可勾选需要批量修改的字段。
          </div>
        </el-form-item>
        <el-form-item label="花型类型">
          <div class="batch-field-row">
            <el-checkbox v-model="batchEditForm.enabled.patternType">修改</el-checkbox>
            <el-select
              v-model="batchEditForm.values.patternType"
              :disabled="!batchEditForm.enabled.patternType"
              filterable
              allow-create
              default-first-option
              clearable
              placeholder="可输入新类型"
            >
              <el-option
                v-for="item in patternTypeOptions"
                :key="item"
                :label="item"
                :value="item"
              />
            </el-select>
          </div>
        </el-form-item>
        <el-form-item label="花型针数">
          <div class="batch-field-row">
            <el-checkbox v-model="batchEditForm.enabled.stitches":max="2147483647" >修改</el-checkbox>
            <el-input-number
              v-model="batchEditForm.values.stitches"
              :max="2147483647" :disabled="!batchEditForm.enabled.stitches"
              :precision="0"
              :step="1"
              :min="0"
              controls-position="right"
            />
          </div>
        </el-form-item>
        <el-form-item label="工价">
          <div class="batch-field-row">
            <el-checkbox v-model="batchEditForm.enabled.unitPrice":max="999999999.999" >修改</el-checkbox>
            <el-input-number
              v-model="batchEditForm.values.unitPrice"
              :max="999999999.999" :disabled="!batchEditForm.enabled.unitPrice"
              :precision="3"
              :step="0.001"
              :min="0"
              controls-position="right"
            />
          </div>
        </el-form-item>
        <el-form-item label="订单编号">
          <div class="batch-field-row">
            <el-checkbox v-model="batchEditForm.enabled.orderNo">修改</el-checkbox>
            <el-select
              v-model="batchEditForm.values.orderNo"
              :disabled="!batchEditForm.enabled.orderNo"
              filterable
              clearable
              placeholder="请选择订单编号"
            >
              <el-option
                v-for="item in orderNoOptions"
                :key="item"
                :label="item"
                :value="item"
              />
            </el-select>
            <el-button
              icon="el-icon-plus"
              :disabled="!batchEditForm.enabled.orderNo"
              @click="openQuickCreateDialog('orderNo')"
            >
              新增
            </el-button>
          </div>
        </el-form-item>
      </el-form>
      <span slot="footer" class="dialog-footer">
        <el-button @click="showBatchEditDialog = false">{{ $t('common.cancel') }}</el-button>
        <el-button type="primary" :loading="savingBatchEdit" @click="submitBatchEdit">
          保存
        </el-button>
      </span>
    </el-dialog>

    <el-dialog
      append-to-body
      :title="$t('file.selectDevice')"
      :visible.sync="showDeviceDialog"
      width="600px"
     :close-on-click-modal="false" :close-on-press-escape="false">
      <el-tree
        ref="deviceTree"
        :data="deviceTree"
        show-checkbox
        node-key="_nodeKey"
        default-expand-all
        :props="{ children: 'children', label: 'label' }"
      />
      <div class="dialog-tip">同一设备按队列顺序下发；设备缝纫中或关机时会等待，队首任务等待超过10分钟才判定失败。</div>
      <span slot="footer" class="dialog-footer">
        <el-button @click="showDeviceDialog = false">{{ $t('common.cancel') }}</el-button>
        <el-button type="primary" :loading="downloadSubmitting" @click="confirmDownload">确认下发</el-button>
      </span>
    </el-dialog>

    <el-dialog
      append-to-body
      :title="uploadHistoryMode ? '上传历史' : '上传队列'"
      :visible.sync="showUploadQueueDialog"
      width="920px"
      @opened="syncUploadQueueDialogTableHeight"
     :close-on-click-modal="false" :close-on-press-escape="false">
      <div class="upload-queue-actions">
        <el-button size="small" type="primary" plain :disabled="uploadQueueLoading" @click="toggleUploadHistory">{{ uploadHistoryMode ? '返回队列' : '查看上传历史' }}</el-button>
          <el-button size="small" icon="el-icon-refresh" @click="fetchUploadQueue">
          刷新
        </el-button>
        <el-button v-if="!uploadHistoryMode" size="small" type="danger" icon="el-icon-delete" :disabled="!uploadQueueList.some(row => ['completed', 'failed', 'canceled'].includes(row.status))" @click="clearUploadHistory">
          清理已结束
        </el-button>
      </div>
      <el-table
        ref="uploadQueueTableRef"
        v-loading="uploadQueueLoading"
        :data="uploadQueueList"
        border
        :max-height="uploadQueueTableMaxHeight"
      >
        <el-table-column type="index" label="序号" width="60" align="center" />
        <el-table-column prop="deviceName" label="设备" width="140"  show-overflow-tooltip />
        <el-table-column prop="fileName" label="设备文件名" min-width="180"  show-overflow-tooltip />
        <el-table-column prop="patternName" label="回传后花型" min-width="160"  show-overflow-tooltip />
        <el-table-column prop="status" label="状态" width="110" align="center">
          <template slot-scope="scope">
            <el-tag :type="getUploadStatusType(scope.row.status)" size="small">
              {{ getUploadStatusText(scope.row.status) }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column v-if="!uploadHistoryMode" prop="progress" label="进度" width="160">
          <template slot-scope="scope">
            <el-progress :percentage="scope.row.progress" :stroke-width="14" text-inside />
          </template>
        </el-table-column>
        <el-table-column prop="message" label="备注" min-width="130"  show-overflow-tooltip />
        <el-table-column prop="createTime" label="创建时间" width="170"  show-overflow-tooltip />
        <el-table-column v-if="uploadHistoryMode" prop="deviceCode" label="设备编号" width="115" />
        <el-table-column v-if="uploadHistoryMode" prop="operatorName" label="操作人" width="105" />
        <el-table-column v-if="uploadHistoryMode" prop="updateTime" label="状态更新时间" width="170" />
        <el-table-column v-if="!uploadHistoryMode" label="操作" width="130" align="center">
          <template slot-scope="scope">
            <el-button
              v-if="scope.row.status === 'waiting' || scope.row.status === 'uploading'"
              type="text"
              size="small"
              :disabled="scope.row.status === 'uploading'" @click="handlePauseUploadTask(scope.row)"
            >
              暂停
            </el-button>
            <el-button
              v-else-if="scope.row.status === 'paused'"
              type="text"
              size="small"
              @click="handleResumeUploadTask(scope.row)"
            >
              继续
            </el-button>
            <el-button
              v-if="scope.row.status === 'waiting' || scope.row.status === 'uploading' || scope.row.status === 'paused'"
              type="text"
              size="small"
              class="danger-text"
              :disabled="scope.row.status === 'uploading'" @click="handleCancelUploadTask(scope.row)"
            >
              取消
            </el-button>
            <span v-if="scope.row.status === 'completed' || scope.row.status === 'failed' || scope.row.status === 'canceled'" class="text-muted">-</span>
          </template>
        </el-table-column>
      </el-table>
      <el-pagination
        :current-page="uploadQueuePagination.page"
        :page-size="uploadQueuePagination.pageSize"
        :total="uploadQueuePagination.total"
        :page-sizes="[10, 20, 50, 100]"
        layout="total, sizes, prev, pager, next, jumper"
        @size-change="handleUploadQueueSizeChange"
        @current-change="handleUploadQueuePageChange"
      />
    </el-dialog>

    <el-dialog
      append-to-body
      title="同名花型处理"
      :visible.sync="showUploadConflictDialog"
      width="620px"
      @closed="handleUploadConflictDialogClosed"
     :close-on-click-modal="false" :close-on-press-escape="false">
      <div class="conflict-dialog-intro">
        检测到服务器中已存在同名花型，请选择处理方式。
      </div>
      <el-radio-group v-model="uploadConflictForm.mode" class="conflict-mode-group">
        <el-radio label="overwrite">覆盖同名花型</el-radio>
        <el-radio label="rename">重命名后新增</el-radio>
      </el-radio-group>
      <div v-if="uploadConflictForm.mode === 'rename'" class="conflict-rename-list">
        <div
          v-for="item in uploadConflictDuplicates"
          :key="item.fileId"
          class="conflict-rename-item"
        >
          <div class="conflict-rename-label">
            {{ item.fileName || item.patternName || item.fileId }}
          </div>
          <el-input
            v-model.trim="uploadConflictForm.renameNames[String(item.fileId)]"
            placeholder="请输入新的花型名称"
          />
        </div>
      </div>
      <div v-else class="conflict-overwrite-list">
        <div
          v-for="item in uploadConflictDuplicates"
          :key="item.fileId"
          class="conflict-overwrite-item"
        >
          {{ item.patternName }}
        </div>
      </div>
      <span slot="footer" class="dialog-footer">
        <el-button @click="cancelUploadConflictResolution">取消</el-button>
        <el-button type="primary" @click="confirmUploadConflictResolution">确定</el-button>
      </span>
    </el-dialog>

    <el-dialog
      append-to-body
      title="花型预览"
      :visible.sync="showPreviewDialog"
      width="600px"
     :close-on-click-modal="false" :close-on-press-escape="false">
      <div class="preview-container">
        <div class="preview-placeholder">
          <i class="el-icon-picture-outline"></i>
          <p>花型预览图</p>
        </div>
        <div class="preview-info">
          <el-descriptions :column="2" border size="small">
            <el-descriptions-item label="文件名">{{ previewPattern.name }}</el-descriptions-item>
            <el-descriptions-item label="文件大小">{{ previewPattern.size }}</el-descriptions-item>
            <el-descriptions-item label="花型类型">{{ previewPattern.patternType || '-' }}</el-descriptions-item>
            <el-descriptions-item label="针数">{{ previewPattern.stitches || 0 }}</el-descriptions-item>
            <el-descriptions-item label="工价">{{ formatPrice(previewPattern.unitPrice) }}</el-descriptions-item>
            <el-descriptions-item label="订单号">{{ previewPattern.orderNo || '-' }}</el-descriptions-item>
          </el-descriptions>
        </div>
      </div>
    </el-dialog>

    <el-dialog
      append-to-body
      :title="quickCreateDialog.mode === 'patternType' ? '新增花型类型' : '新增订单编号'"
      :visible.sync="quickCreateDialog.visible"
      width="420px"
      @closed="resetQuickCreateDialog"
     :close-on-click-modal="false" :close-on-press-escape="false">
      <el-form label-width="92px">
        <el-form-item :label="quickCreateDialog.mode === 'patternType' ? '花型类型' : '订单编号'">
          <el-input
            v-model.trim="quickCreateDialog.value"
            :placeholder="quickCreateDialog.mode === 'patternType' ? '请输入花型类型' : '请输入订单编号'"
            @keyup.enter.native="submitQuickCreate"
          />
        </el-form-item>
      </el-form>
      <span slot="footer" class="dialog-footer">
        <el-button @click="quickCreateDialog.visible = false">{{ $t('common.cancel') }}</el-button>
        <el-button type="primary" :loading="quickCreating" @click="submitQuickCreate">
          {{ $t('common.save') }}
        </el-button>
      </span>
    </el-dialog>
  </div>
</template>

<script>
import {
  createOrderNo,
  createPatternType,
  getPatternList,
  getPatternTypes,
  getOrderSummary,
  uploadPattern,
  updatePattern,
  downloadPatternFile,
  downloadPatternFiles,
  batchUpdatePatterns,
  deletePattern,
  downloadToDevice,
  batchDownload,
  getDevicePatternFiles,
  refreshDevicePatternFiles,
  deleteDevicePatternFile,
  uploadDeviceFilesToServer,
  getUploadQueue,
  pauseUploadTask,
  resumeUploadTask,
  cancelUploadTask,
  clearCompletedUploads
} from '@/api/pattern'
import { getDeviceTree, getDeviceList } from '@/api/device'
import { saveResponseWithDialog } from '@/utils/file-export'
import DeviceTreePanel from '@/components/DeviceTreePanel.vue'

const defaultUploadForm = () => ({
  name: '',
  patternType: '',
  stitches: null,
  unitPrice: null,
  orderNo: ''
})

const defaultEditForm = () => ({
  id: null,
  name: '',
  patternType: '',
  stitches: 0,
  unitPrice: 0,
  orderNo: ''
})

const defaultBatchEditForm = () => ({
  enabled: {
    patternType: false,
    stitches: false,
    unitPrice: false,
    orderNo: false
  },
  values: {
    patternType: '',
    stitches: 0,
    unitPrice: 0,
    orderNo: ''
  }
})

const defaultUploadConflictForm = () => ({
  mode: 'rename',
  renameNames: {}
})

const supportedPatternFileExtensions = ['.slw', '.xdg', '.nsp', '.ntp', '.mtp', '.sdt', '.vdt']
const legacyPatternFileExtensions = ['.sdg', '.dst']
const patternFileExtensions = [...supportedPatternFileExtensions, ...legacyPatternFileExtensions]

const connectedDeviceStatuses = ['idle', 'working']

export default {
  name: 'PatternList',
  components: {
    DeviceTreePanel
  },
  data() {
    return {
      loading: false,
      tableData: [],
      selectedRows: [],
      deviceFilter: {
        label: '',
        nodeType: '',
        deviceId: '',
        deviceIds: []
      },
      selectedPatternDeviceIds: [],
      searchForm: {
        keyword: '',
        patternType: '',
        orderNo: '',
        dateRange: []
      },
      pagination: {
        page: 1,
        pageSize: 10,
        total: 0
      },
      patternTypeOptions: [],
      orderNoOptions: [],
      showUploadDialog: false,
      uploadFileList: [],
      uploadForm: defaultUploadForm(),
      activeUploadFileUid: '',
      applyingUploadForm: false,
      uploadInitialPreferredForm: null,
      uploading: false,
      showEditDialog: false,
      editForm: defaultEditForm(),
      savingEdit: false,
      localDownloadingIds: [],
      localDownloadingAll: false,
      showBatchEditDialog: false,
      batchEditForm: defaultBatchEditForm(),
      savingBatchEdit: false,
      showDeviceDialog: false,
      downloadPatternIds: [],
      deviceTree: [],
      deviceOptions: [],
      showDeviceFileDialog: false,
      deviceFileLoading: false,
      deviceFileList: [],
      deviceFilesLastUpdatedAt: '',
      deviceFilesRequest: 0,
      refreshingDeviceIds: [],
      deviceFileSelectedRows: [],
      deviceFileQuery: {
        deviceId: '',
        keyword: '',
        patternType: ''
      },
      deviceFilePagination: {
        page: 1,
        pageSize: 10,
        total: 0
      },
      uploadingFromDevice: false,
      showUploadQueueDialog: false,
      showUploadConflictDialog: false,
      uploadQueueLoading: false,
      uploadHistoryMode: false,
      uploadQueueList: [],
      uploadConflictDuplicates: [],
      uploadConflictForm: defaultUploadConflictForm(),
      uploadConflictResolver: null,
      uploadQueuePagination: {
        page: 1,
        pageSize: 10,
        total: 0
      },
      queueTimer: null,
      downloadSubmitting: false,
      showPreviewDialog: false,
      previewPattern: {},
      quickCreating: false,
      quickCreateDialog: {
        visible: false,
        mode: 'patternType',
        value: ''
      },
      serverTableHeight: 320,
      deviceFileTableHeight: 320,
      uploadQueueTableMaxHeight: 460,
      supportedPatternFileExtensions
    }
  },
  computed: {
    canServerPatterns() { return this.$store.getters.hasPermission('patternFiles') },
    canDevicePatterns() { return this.$store.getters.hasPermission('devicePatternFiles') },
    selectedDeviceFileOptions() {
      const selected = new Set(this.selectedPatternDeviceIds.map(id => Number(id)))
      return this.deviceOptions.filter(item => selected.has(Number(item.id)))
    }
  },
  watch: {
    uploadForm: {
      deep: true,
      handler() {
        this.syncActiveUploadForm()
      }
    }
  },
  mounted() {
    this.searchForm.patternType = this.$route.query.patternType || ''
    this.searchForm.orderNo = this.$route.query.orderNo || ''
    this.fetchData()
    this.fetchPatternTypes()
    this.fetchOrderNos()
    this.fetchDeviceTree()
    this.fetchDeviceOptions()
    this.queueTimer = setInterval(() => { if (this.showUploadQueueDialog && !this.uploadQueueLoading) this.fetchUploadQueue() }, 2000)
    window.addEventListener('resize', this.syncTableHeights)
  },
  beforeDestroy() {
    clearInterval(this.queueTimer)
    window.removeEventListener('resize', this.syncTableHeights)
  },
  methods: {
    getRequestErrorMessage(error, fallback) {
      return error?.response?.data?.message || error?.message || fallback
    },
    openDeleteLoading(text = '正在删除...') {
      return this.$loading({
        lock: true,
        text,
        spinner: 'el-icon-loading',
        background: 'rgba(255, 255, 255, 0.65)'
      })
    },
    isZeroSizePattern(row) {
      return Number(row?.fileSize || 0) <= 0
    },
    getZeroSizePatterns(rows = []) {
      return rows.filter(row => this.isZeroSizePattern(row))
    },
    showZeroSizeDownloadWarning(rows = []) {
      const names = rows
        .map(row => row.name || row.fileName || `ID ${row.id}`)
        .filter(Boolean)
      const previewNames = names.slice(0, 5).join('、')
      const extraCount = names.length > 5 ? ` 等 ${names.length} 个` : ''
      this.$message.warning(`文件大小为 0 的花型不能下发：${previewNames}${extraCount}`)
    },
    getPatternQueryParams() {
      return {
        keyword: this.searchForm.keyword,
        patternType: this.searchForm.patternType,
        orderNo: this.searchForm.orderNo,
        startDate: this.searchForm.dateRange?.[0],
        endDate: this.searchForm.dateRange?.[1]
      }
    },
    isConnectedDeviceStatus(status) {
      return connectedDeviceStatuses.includes(String(status || '').trim())
    },
    getDeviceOptionRank(device) {
      if (!device) return 99
      if (this.isConnectedDeviceStatus(device.status)) {
        if (device.status === 'working') return 1
        if (device.status === 'idle') return 2
        return 4
      }
      return 99
    },
    formatDeviceOptionLabel(device) {
      const name = device.name || device.deviceName || device.code || `设备${device.id}`
      const status = this.isConnectedDeviceStatus(device.status) ? '开机' : '关机'
      const ip = device.ip ? ` · ${device.ip}` : ''
      const patternName = device.currentPatternName ? ` · ${device.currentPatternName}` : ''
      return `${name} [${status}]${ip}${patternName}`
    },
    resolvePreferredDeviceOptionId(devices = []) {
      const preferredIds = []
      if (this.deviceFilter.deviceId) {
        preferredIds.push(Number(this.deviceFilter.deviceId))
      }
      if (Array.isArray(this.deviceFilter.deviceIds)) {
        this.deviceFilter.deviceIds.forEach(id => preferredIds.push(Number(id)))
      }
      if (this.deviceFileQuery.deviceId) {
        preferredIds.push(Number(this.deviceFileQuery.deviceId))
      }

      const normalizedPreferredIds = preferredIds.filter(id => Number.isFinite(id) && id > 0)
      const matchedPreferred = normalizedPreferredIds.find(id => devices.some(item => Number(item.id) === id))
      if (matchedPreferred) {
        return matchedPreferred
      }

      const firstConnected = devices.find(item => this.isConnectedDeviceStatus(item.status))
      if (firstConnected) {
        return Number(firstConnected.id)
      }

      return devices.length ? Number(devices[0].id) : ''
    },
    resolveDeviceFileTargetFromTree(payload = this.deviceFilter) {
      const candidates = []
      if (payload?.deviceId) {
        candidates.push(Number(payload.deviceId))
      }
      if (Array.isArray(payload?.deviceIds)) {
        payload.deviceIds.forEach(id => candidates.push(Number(id)))
      }

      const optionIds = new Set(this.deviceOptions.map(item => Number(item.id)))
      const matched = candidates.find(id => Number.isFinite(id) && id > 0 && optionIds.has(id))
      if (matched) {
        return matched
      }
      return ''
    },
    formatPrice(value) {
      const num = Number(value || 0)
      return num.toFixed(3)
    },
    openQuickCreateDialog(mode) {
      this.quickCreateDialog = {
        visible: true,
        mode,
        value: ''
      }
    },
    resetQuickCreateDialog() {
      this.quickCreating = false
      this.quickCreateDialog = {
        visible: false,
        mode: 'patternType',
        value: ''
      }
    },
    async submitQuickCreate() {
      const value = String(this.quickCreateDialog.value || '').trim()
      if (!value) {
        this.$message.warning(this.quickCreateDialog.mode === 'patternType' ? '花型类型不能为空' : '订单编号不能为空')
        return
      }

      this.quickCreating = true
      try {
        const res = this.quickCreateDialog.mode === 'patternType'
          ? await createPatternType({ value })
          : await createOrderNo({ value })

        if (res.code === 0) {
          if (this.quickCreateDialog.mode === 'patternType') {
            await this.fetchPatternTypes()
            if (this.showEditDialog) {
              this.editForm.patternType = value
            } else if (this.showBatchEditDialog) {
              this.batchEditForm.values.patternType = value
            } else {
              this.uploadForm.patternType = value
            }
          } else {
            await this.fetchOrderNos()
            if (this.showEditDialog) {
              this.editForm.orderNo = value
            } else if (this.showBatchEditDialog) {
              this.batchEditForm.values.orderNo = value
            } else {
              this.uploadForm.orderNo = value
            }
          }
          this.$message.success(this.quickCreateDialog.mode === 'patternType' ? '花型类型已新增' : '订单编号已新增')
          this.quickCreateDialog.visible = false
        } else {
          this.$message.error(res.message || '新增失败')
        }
      } catch (error) {
        console.error('Quick create failed:', error)
        this.$message.error('新增失败')
      } finally {
        this.quickCreating = false
      }
    },
    async fetchData() {
      if (!this.canServerPatterns) return
      this.loading = true
      try {
        const res = await getPatternList({
          ...this.getPatternQueryParams(),
          page: this.pagination.page,
          pageSize: this.pagination.pageSize
        })
        if (res.code === 0) {
          this.tableData = res.data.list || []
          this.pagination.total = res.data.total || 0
          const lastPage = Math.max(1, Math.ceil(this.pagination.total / this.pagination.pageSize))
          if (this.pagination.page > lastPage) { this.pagination.page = lastPage; return this.fetchData() }
          this.$nextTick(() => {
            this.syncTableHeights()
          })
        }
      } catch (error) {
        console.error('Failed to fetch patterns:', error)
        this.$message.error('获取花型列表失败')
      } finally {
        this.loading = false
      }
    },
    async fetchPatternTypes() {
      if (!this.canServerPatterns) return
      try {
        const res = await getPatternTypes()
        if (res.code === 0) {
          this.patternTypeOptions = res.data || []
        }
      } catch (error) {
        console.error('Failed to fetch pattern types:', error)
      }
    },
    async fetchOrderNos() {
      if (!this.canServerPatterns) return
      try {
        const res = await getOrderSummary()
        if (res.code === 0) {
          this.orderNoOptions = (res.data || []).map(item => item.value).filter(Boolean)
        }
      } catch (error) {
        console.error('Failed to fetch order summary:', error)
      }
    },
    async fetchDeviceTree() {
      try {
        const res = await getDeviceTree()
        if (res.code === 0) {
          this.deviceTree = this.attachNodeKeys(res.data || [])
        }
      } catch (error) {
        console.error('Failed to fetch device tree:', error)
      }
    },
    attachNodeKeys(nodes = []) {
      return nodes.map(node => {
        const nodeType = node.type === 'device' ? 'device' : 'group'
        const children = Array.isArray(node.children) ? this.attachNodeKeys(node.children) : []
        return {
          ...node,
          _nodeKey: `${nodeType}-${node.id}`,
          children
        }
      })
    },
    async fetchDeviceOptions(options = {}) {
      const shouldAutoLoad = options.autoLoad !== false
      try {
        const res = await getDeviceList({ page: 1, pageSize: 1000 })
        if (res.code === 0) {
          const list = Array.isArray(res.data) ? res.data : (res.data?.list || [])
          const normalizedDevices = list.map(item => ({
            id: item.id || item.ID,
            name: item.name || item.deviceName || item.code || `设备${item.id || item.ID}`,
            code: item.code || '',
            ip: item.ip || '',
            status: item.status || '',
            currentPatternName: item.currentPatternName || ''
          }))

          normalizedDevices.sort((a, b) => {
            const rankDiff = this.getDeviceOptionRank(a) - this.getDeviceOptionRank(b)
            if (rankDiff !== 0) return rankDiff
            return String(a.name || '').localeCompare(String(b.name || ''), 'zh-Hans-CN')
          })

          this.deviceOptions = normalizedDevices.map(item => ({
            id: item.id,
            name: this.formatDeviceOptionLabel(item),
            deviceName: item.name,
            status: item.status
          }))

          if (this.selectedPatternDeviceIds.length) {
            this.syncDeviceFileQueryDeviceId()
            if (shouldAutoLoad) {
              this.fetchDeviceFileList()
            }
            return
          }

          this.deviceFileQuery.deviceId = ''
          if (shouldAutoLoad) {
            this.fetchDeviceFileList()
          }
          return
        }
      } catch (error) {
        console.error('Failed to fetch device options:', error)
      }
    },
    handleSearch() {
      this.pagination.page = 1
      this.fetchData()
    },
    handleReset() {
      this.searchForm = { keyword: '', patternType: '', orderNo: '', dateRange: [] }
      this.handleSearch()
    },
    handleSelectionChange(rows) {
      this.selectedRows = rows
    },
    async handleDeviceTreeChange(payload) {
      this.deviceFilter = payload
      if (!payload?.nodeType) {
        this.selectedPatternDeviceIds = []
        this.syncDeviceFileQueryDeviceId()
        this.handleDeviceFileDeviceChange()
      }
    },
    async handleDeviceTreeCheckedDevicesChange(payload = {}) {
      const ids = Array.from(new Set((payload.deviceIds || [])
        .map(id => Number(id))
        .filter(id => Number.isFinite(id) && id > 0)))
      this.selectedPatternDeviceIds = ids
      if (!this.deviceOptions.length) {
        await this.fetchDeviceOptions({ autoLoad: false })
      }
      this.syncDeviceFileQueryDeviceId(ids)
      this.handleDeviceFileDeviceChange()
    },
    handleSizeChange(size) {
      this.pagination.pageSize = size
      this.pagination.page = 1
      this.fetchData()
    },
    handlePageChange(page) {
      this.pagination.page = page
      this.fetchData()
    },
    async openUploadDialog() {
      await this.fetchOrderNos()
      this.showUploadDialog = true
    },
    resetUploadDialog() {
      this.uploadFileList = []
      this.uploadForm = defaultUploadForm()
      this.activeUploadFileUid = ''
      this.applyingUploadForm = false
      this.uploadInitialPreferredForm = null
      if (this.$refs.uploadRef) {
        this.$refs.uploadRef.clearFiles()
      }
    },
    getUploadFileName(file) {
      return String(file?.name || file?.raw?.name || '').trim()
    },
    getKnownPatternFileExtension(fileName) {
      const normalized = String(fileName || '').trim().toLowerCase()
      return patternFileExtensions.find(ext => normalized.endsWith(ext)) || ''
    },
    trimKnownPatternFileExtension(fileName) {
      const value = String(fileName || '').trim()
      const ext = this.getKnownPatternFileExtension(value)
      return ext ? value.slice(0, -ext.length).trim() : value
    },
    getUploadPatternDefaultName(file) {
      return this.trimKnownPatternFileExtension(this.getUploadFileName(file))
    },
    getUploadOptionalNumber(value) {
      if (value === null || value === undefined || value === '') {
        return null
      }
      const num = Number(value)
      return Number.isFinite(num) ? num : null
    },
    normalizeUploadFormInput(form = {}) {
      return {
        name: String(form.name || '').trim(),
        patternType: String(form.patternType || '').trim(),
        stitches: this.getUploadOptionalNumber(form.stitches),
        unitPrice: this.getUploadOptionalNumber(form.unitPrice),
        orderNo: String(form.orderNo || '').trim()
      }
    },
    hasUploadFormInput(form = {}) {
      const normalized = this.normalizeUploadFormInput(form)
      return Boolean(
        normalized.name ||
        normalized.patternType ||
        normalized.stitches !== null ||
        normalized.unitPrice !== null ||
        normalized.orderNo
      )
    },
    createUploadFileForm(file) {
      return {
        name: this.getUploadPatternDefaultName(file),
        patternType: '',
        stitches: null,
        unitPrice: null,
        orderNo: ''
      }
    },
    mergeUploadFileForm(file, preferredForm = null) {
      const detectedForm = this.createUploadFileForm(file)
      if (!preferredForm) {
        return detectedForm
      }
      return {
        name: preferredForm.name || detectedForm.name,
        patternType: preferredForm.patternType || detectedForm.patternType,
        stitches: preferredForm.stitches !== null ? preferredForm.stitches : detectedForm.stitches,
        unitPrice: preferredForm.unitPrice !== null ? preferredForm.unitPrice : detectedForm.unitPrice,
        orderNo: preferredForm.orderNo || detectedForm.orderNo
      }
    },
    ensureUploadFileForm(file, preferredForm = null) {
      if (!file) {
        return defaultUploadForm()
      }
      if (!file._patternForm) {
        this.$set(file, '_patternForm', this.mergeUploadFileForm(file, preferredForm))
      }
      return file._patternForm
    },
    findUploadFileByUid(uid) {
      return this.uploadFileList.find(item => item.uid === uid)
    },
    applyUploadFormFromFile(file) {
      const form = this.ensureUploadFileForm(file)
      this.applyingUploadForm = true
      this.uploadForm = {
        name: form.name || this.getUploadPatternDefaultName(file),
        patternType: form.patternType || '',
        stitches: this.getUploadOptionalNumber(form.stitches),
        unitPrice: this.getUploadOptionalNumber(form.unitPrice),
        orderNo: form.orderNo || ''
      }
      this.$nextTick(() => {
        this.applyingUploadForm = false
      })
    },
    syncActiveUploadForm() {
      if (this.applyingUploadForm || !this.activeUploadFileUid) {
        return
      }
      const file = this.findUploadFileByUid(this.activeUploadFileUid)
      if (!file) {
        return
      }
      this.$set(file, '_patternForm', this.normalizeUploadFormInput(this.uploadForm))
    },
    selectUploadFile(file) {
      if (!file) {
        return
      }
      this.syncActiveUploadForm()
      this.activeUploadFileUid = file.uid
      this.applyUploadFormFromFile(file)
    },
    handleFileChange(file, fileList) {
      if (!this.activeUploadFileUid && !this.uploadFileList.length && this.hasUploadFormInput(this.uploadForm)) {
        this.uploadInitialPreferredForm = this.normalizeUploadFormInput(this.uploadForm)
      }
      const preferredForm = this.uploadInitialPreferredForm
      this.uploadFileList = fileList
      this.uploadFileList.forEach(item => this.ensureUploadFileForm(item, preferredForm))
      const activeFile = this.findUploadFileByUid(this.activeUploadFileUid)
      if (!activeFile && this.uploadFileList.length) {
        this.selectUploadFile(this.uploadFileList[0])
      }
    },
    handleFileRemove(file, fileList) {
      const removedActiveFile = file?.uid === this.activeUploadFileUid
      this.uploadFileList = fileList
      if (removedActiveFile) {
        if (this.uploadFileList.length) {
          this.selectUploadFile(this.uploadFileList[0])
        } else {
          this.activeUploadFileUid = ''
          this.uploadInitialPreferredForm = null
          this.uploadForm = defaultUploadForm()
        }
      }
    },
    removeUploadFile(file) {
      if (this.$refs.uploadRef?.handleRemove) {
        this.$refs.uploadRef.handleRemove(file)
        return
      }
      this.handleFileRemove(file, this.uploadFileList.filter(item => item.uid !== file.uid))
    },
    getUploadFileDisplayValue(file, field) {
      const form = this.ensureUploadFileForm(file)
      return form[field]
    },
    formatUploadOptionalNumber(value, precision = 0) {
      const num = this.getUploadOptionalNumber(value)
      if (num === null) {
        return '-'
      }
      return precision > 0 ? num.toFixed(precision) : String(num)
    },
    getUploadFileRowClass({ row }) {
      return row?.uid === this.activeUploadFileUid ? 'upload-file-row-active' : ''
    },
    buildUploadFormData(file) {
      const form = this.ensureUploadFileForm(file)
      const uploadName = String(form.name || '').trim() || this.getUploadPatternDefaultName(file)
      const formData = new FormData()
      formData.append('file', file.raw)
      if (uploadName) {
        formData.append('name', uploadName)
      }
      if (form.patternType) {
        formData.append('patternType', String(form.patternType).trim())
      }
      const stitches = this.getUploadOptionalNumber(form.stitches)
      if (stitches !== null) {
        formData.append('stitches', String(Math.max(0, Math.trunc(stitches))))
      }
      const unitPrice = this.getUploadOptionalNumber(form.unitPrice)
      if (unitPrice !== null) {
        formData.append('unitPrice', String(Math.max(0, unitPrice).toFixed(3)))
      }
      if (form.orderNo) {
        formData.append('orderNo', String(form.orderNo).trim())
      }
      return formData
    },
    async handleUpload() {
      if (this.uploadFileList.length === 0) {
        this.$message.warning('请选择要上传的文件')
        return
      }

      this.syncActiveUploadForm()
      const uploadFiles = [...this.uploadFileList]

      this.uploading = true
      let successCount = 0
      const failedFiles = []
      try {
        for (const file of uploadFiles) {
          try {
            const res = await uploadPattern(this.buildUploadFormData(file))
            if (res.code === 0) {
              successCount += 1
            } else {
              failedFiles.push(this.getUploadFileName(file))
            }
          } catch (error) {
            console.error('Upload failed:', error)
            failedFiles.push(this.getUploadFileName(file))
          }
        }

        if (successCount > 0) {
          this.fetchPatternTypes()
          this.fetchOrderNos()
          this.fetchData()
        }
        if (failedFiles.length === 0) {
          this.$message.success(successCount > 1 ? `成功上传 ${successCount} 个文件` : '上传成功')
          this.showUploadDialog = false
        } else if (successCount > 0) {
          this.$message.warning(`成功上传 ${successCount} 个文件，失败 ${failedFiles.length} 个`)
        } else {
          this.$message.error('上传失败')
        }
      } catch (error) {
        console.error('Upload failed:', error)
        this.$message.error('上传失败')
      } finally {
        this.uploading = false
      }
    },
    async openDeviceFileDialog() {
      if (!this.deviceOptions.length) {
        await this.fetchDeviceOptions({ autoLoad: false })
      }
      this.handleDeviceFileSearch()
      this.$nextTick(() => {
        this.$refs.deviceFileSection?.scrollIntoView({ behavior: 'smooth', block: 'start' })
      })
    },
    handleDeviceFileSelectionChange(rows) {
      this.deviceFileSelectedRows = rows
    },
    async handleDeviceNameClick(payload) {
      const deviceId = Number(payload.deviceId)
      if (!this.canDevicePatterns || !deviceId) return
      if (!this.selectedPatternDeviceIds.includes(deviceId)) {
        this.selectedPatternDeviceIds = [...this.selectedPatternDeviceIds, deviceId]
      }
      this.deviceFileQuery.deviceId = deviceId
      this.deviceFilePagination.page = 1
      this.deviceFileSelectedRows = []
      this.deviceFileList = []
      this.deviceFilesLastUpdatedAt = ''
      ++this.deviceFilesRequest
      if (this.refreshingDeviceIds.includes(deviceId)) return
      this.refreshingDeviceIds.push(deviceId)
      this.deviceFileLoading = true
      try {
        await refreshDevicePatternFiles(deviceId)
      } catch (error) {
        if (Number(this.deviceFileQuery.deviceId) === deviceId) {
          this.$message.error(this.getRequestErrorMessage(error, '读取设备花型失败，显示上次缓存'))
        }
      } finally {
        this.refreshingDeviceIds = this.refreshingDeviceIds.filter(id => id !== deviceId)
        if (Number(this.deviceFileQuery.deviceId) === deviceId) await this.fetchDeviceFileList()
      }
    },
    handleDeviceFileDeviceChange() {
      this.deviceFilesLastUpdatedAt = ''
      this.deviceFileSelectedRows = []
      this.$refs.deviceFileTableRef?.clearSelection()
      this.deviceFilePagination.page = 1
      this.fetchDeviceFileList()
    },
    handleDeviceFileSearch() {
      this.deviceFilePagination.page = 1
      this.fetchDeviceFileList()
    },
    syncDeviceFileQueryDeviceId(ids = this.selectedPatternDeviceIds) {
      const normalizedIds = Array.from(new Set((ids || [])
        .map(id => Number(id))
        .filter(id => Number.isFinite(id) && id > 0)))
      if (!normalizedIds.length) {
        this.deviceFileQuery.deviceId = ''
        return
      }
      const currentDeviceId = Number(this.deviceFileQuery.deviceId || 0)
      if (!Number.isFinite(currentDeviceId) || !normalizedIds.includes(currentDeviceId)) {
        this.deviceFileQuery.deviceId = normalizedIds[0]
      }
    },
    resetDeviceFileSearch() {
      this.deviceFileQuery = {
        deviceId: this.deviceFileQuery.deviceId || '',
        keyword: '',
        patternType: ''
      }
      this.handleDeviceFileSearch()
    },
    handleDeviceFileSizeChange(size) {
      this.deviceFilePagination.pageSize = size
      this.fetchDeviceFileList()
    },
    handleDeviceFilePageChange(page) {
      this.deviceFilePagination.page = page
      this.fetchDeviceFileList()
    },
    getDeviceFileQueryDeviceIds() {
      const queryDeviceId = Number(this.deviceFileQuery.deviceId || 0)
      if (Number.isFinite(queryDeviceId) && queryDeviceId > 0) {
        return [queryDeviceId]
      }
      const firstSelectedDeviceId = this.selectedPatternDeviceIds
        .map(id => Number(id))
        .find(id => Number.isFinite(id) && id > 0)
      return firstSelectedDeviceId ? [firstSelectedDeviceId] : []
    },
    async fetchDeviceFileList() {
      const generation = ++this.deviceFilesRequest
      if (!this.canDevicePatterns) return
      const deviceIds = this.getDeviceFileQueryDeviceIds()
      if (!deviceIds.length) {
        this.deviceFileList = []
        this.deviceFilesLastUpdatedAt = ''
        this.deviceFilePagination.total = 0
        this.deviceFileLoading = false
        return
      }

      this.deviceFileLoading = true
      try {
        const deviceNameMap = new Map(this.deviceOptions.map(item => [Number(item.id), item.deviceName || item.name]))
        const res = await getDevicePatternFiles({
          deviceId: deviceIds[0],
          keyword: this.deviceFileQuery.keyword,
          patternType: this.deviceFileQuery.patternType,
          page: this.deviceFilePagination.page,
          pageSize: this.deviceFilePagination.pageSize
        })
        if (generation !== this.deviceFilesRequest || Number(this.deviceFileQuery.deviceId) !== deviceIds[0]) return
        this.deviceFilesLastUpdatedAt = res.data?.lastUpdatedAt ? new Date(res.data.lastUpdatedAt).toLocaleString() : ''
        const rows = []
        if (res.code === 0) {
          const deviceId = deviceIds[0]
          const deviceName = deviceNameMap.get(Number(deviceId)) || `设备${deviceId}`
          ;(res.data.list || []).forEach(item => {
            rows.push({
              ...item,
              sourceDeviceId: deviceId,
              deviceName
            })
          })
        }
        rows.sort((a, b) => String(b.updateTime || '').localeCompare(String(a.updateTime || '')))
        this.deviceFilePagination.total = Number(res.data?.total || 0)
        this.deviceFileList = rows
        this.$nextTick(() => {
          this.syncTableHeights()
        })
      } catch (error) {
        if (generation !== this.deviceFilesRequest) return
        console.error('Failed to fetch device files:', error)
        this.$message.error(this.getRequestErrorMessage(error, '获取设备文件失败'))
      } finally {
        if (generation === this.deviceFilesRequest) this.deviceFileLoading = false
      }
    },
    async handleDeleteDeviceFile(row) {
      this.$confirm('确定要删除设备中的该文件吗？', this.$t('common.warning'), {
        confirmButtonText: this.$t('common.confirm'),
        cancelButtonText: this.$t('common.cancel'),
        type: 'warning'
      }).then(async () => {
        const loadingInstance = this.openDeleteLoading('正在删除设备文件...')
        try {
          const res = await deleteDevicePatternFile(row.id)
          if (res.code === 0) {
            this.$message.success('删除成功')
            this.fetchDeviceFileList()
          }
        } catch (error) {
          console.error('Delete device file failed:', error)
          this.$message.error(this.getRequestErrorMessage(error, '删除设备文件失败'))
        } finally {
          loadingInstance.close()
        }
      }).catch(() => {})
    },
    syncTableHeights() {
      this.$nextTick(() => {
        const viewportWidth = window.innerWidth || document.documentElement.clientWidth || 1366
        if (viewportWidth <= 1200) {
          const isCompact = viewportWidth <= 640
          this.serverTableHeight = isCompact ? 260 : 320
          this.deviceFileTableHeight = isCompact ? 280 : 340
          this.syncUploadQueueDialogTableHeight()
          return
        }

        const syncHeight = (cardRefName, tableRefName, stateKey, minHeight = 220) => {
          const card = this.$refs[cardRefName] && this.$refs[cardRefName].$el
          const table = this.$refs[tableRefName] && this.$refs[tableRefName].$el
          if (!card || !table) return
          const body = card.querySelector('.el-card__body')
          if (!body) return
          let occupied = 0
          Array.from(body.children).forEach(child => {
            if (child === table) return
            occupied += child.offsetHeight
          })
          this[stateKey] = Math.max(minHeight, body.clientHeight - occupied - 16)
        }

        syncHeight('serverPatternSection', 'serverTableRef', 'serverTableHeight', 240)
        syncHeight('deviceFileSection', 'deviceFileTableRef', 'deviceFileTableHeight', 220)
        this.syncUploadQueueDialogTableHeight()
      })
    },
    syncUploadQueueDialogTableHeight() {
      this.$nextTick(() => {
        if (!this.showUploadQueueDialog) return
        const viewportHeight = window.innerHeight || document.documentElement.clientHeight || 900
        this.uploadQueueTableMaxHeight = Math.max(240, viewportHeight - 320)
      })
    },
    async handleUploadFromDevice() {
      const uploadDeviceId = this.resolveSelectedDeviceFileDeviceId()
      if (!uploadDeviceId) {
        this.$message.warning('请先选择设备')
        return
      }
      if (!this.deviceFileSelectedRows.length) {
        this.$message.warning('请至少选择一个设备文件')
        return
      }

      this.uploadingFromDevice = true
      try {
        let res = null
        try {
          res = await this.submitUploadFromDeviceRequest(uploadDeviceId, 'ask')
        } catch (error) {
          const duplicates = Array.isArray(error?.response?.data?.data?.duplicates)
            ? error.response.data.data.duplicates
            : []
          if (error?.response?.status !== 409 || !duplicates.length) {
            throw error
          }

          const conflictDecision = await this.promptUploadConflictResolution(duplicates)
          if (!conflictDecision?.mode) {
            return
          }
          res = await this.submitUploadFromDeviceRequest(uploadDeviceId, conflictDecision.mode, conflictDecision.renameNames || {})
        }

        if (res.code === 0) {
          this.$message.success(`已加入上传队列，共 ${res.data.queued || 0} 个任务`)
          this.uploadHistoryMode = false
          this.uploadQueuePagination.page = 1
          this.showUploadQueueDialog = true
          this.fetchData()
          this.fetchPatternTypes()
          this.fetchUploadQueue()

        }
      } catch (error) {
        console.error('Upload device files failed:', error)
        this.$message.error(this.getRequestErrorMessage(error, '回传设备文件失败'))
      } finally {
        this.uploadingFromDevice = false
      }
    },
    submitUploadFromDeviceRequest(uploadDeviceId, conflictMode = 'ask', renameNames = {}) {
      return uploadDeviceFilesToServer({
        deviceId: uploadDeviceId,
        fileIds: this.deviceFileSelectedRows.map(item => item.id),
        selectedFiles: this.deviceFileSelectedRows.map(item => ({
          id: item.id,
          patternNo: item.patternNo,
          fileName: item.fileName
        })),
        conflictMode,
        renameNames
      }, {
        suppressErrorMessage: true
      })
    },
    resolveSelectedDeviceFileDeviceId() {
      const queryDeviceId = Number(this.deviceFileQuery.deviceId || 0)
      if (Number.isFinite(queryDeviceId) && queryDeviceId > 0) {
        return queryDeviceId
      }
      const selectedDeviceIds = Array.from(new Set(this.deviceFileSelectedRows
        .map(item => Number(item.sourceDeviceId || item.deviceId || 0))
        .filter(id => Number.isFinite(id) && id > 0)))
      if (selectedDeviceIds.length === 1) {
        return selectedDeviceIds[0]
      }
      if (selectedDeviceIds.length > 1) {
        this.$message.warning('一次只能回传同一台设备的文件')
      }
      return 0
    },
    async refreshDeviceFilesAfterUpload(deviceId) {
      this.deviceFileSelectedRows = []
      this.$refs.deviceFileTableRef?.clearSelection()
      if (deviceId && this.selectedPatternDeviceIds.length <= 1) {
        this.deviceFileQuery.deviceId = Number(deviceId)
      }
      await this.fetchDeviceFileList()
    },
    async promptUploadConflictResolution(duplicates = []) {
      const renameNames = {}
      for (const item of duplicates) {
        renameNames[String(item.fileId)] = `${item.patternName || item.fileName || '新花型'}(1)`
      }
      this.uploadConflictDuplicates = duplicates.map(item => ({ ...item }))
      this.uploadConflictForm = {
        mode: 'rename',
        renameNames
      }
      this.showUploadConflictDialog = true
      return new Promise(resolve => {
        this.uploadConflictResolver = resolve
      })
    },
    resolveUploadConflict(result) {
      const resolver = this.uploadConflictResolver
      this.uploadConflictResolver = null
      this.showUploadConflictDialog = false
      this.uploadConflictDuplicates = []
      this.uploadConflictForm = defaultUploadConflictForm()
      if (typeof resolver === 'function') {
        resolver(result)
      }
    },
    cancelUploadConflictResolution() {
      this.resolveUploadConflict({ mode: '', renameNames: {} })
    },
    confirmUploadConflictResolution() {
      if (this.uploadConflictForm.mode === 'rename') {
        const renameNames = {}
        for (const item of this.uploadConflictDuplicates) {
          const nextName = String(this.uploadConflictForm.renameNames[String(item.fileId)] || '').trim()
          if (!nextName) {
            this.$message.warning(`请为“${item.fileName || item.patternName || item.fileId}”输入新名称`)
            return
          }
          renameNames[String(item.fileId)] = nextName
        }
        this.resolveUploadConflict({ mode: 'rename', renameNames })
        return
      }
      this.resolveUploadConflict({ mode: 'rename', renameNames: {} })
    },
    handleUploadConflictDialogClosed() {
      if (this.uploadConflictResolver) {
        this.resolveUploadConflict({ mode: '', renameNames: {} })
      }
    },
    openUploadQueueDialog() {
      this.uploadHistoryMode = false
      this.showUploadQueueDialog = true
      this.uploadQueuePagination.page = 1
      this.syncUploadQueueDialogTableHeight()
      this.fetchUploadQueue()
    },
    handleUploadQueueSizeChange(size) {
      this.uploadQueuePagination.pageSize = size
      this.fetchUploadQueue()
    },
    handleUploadQueuePageChange(page) {
      this.uploadQueuePagination.page = page
      this.fetchUploadQueue()
    },
    toggleUploadHistory() {
      this.uploadHistoryMode = !this.uploadHistoryMode
      this.uploadQueueList = []
      this.uploadQueuePagination.page = 1
      this.uploadQueuePagination.total = 0
      this.fetchUploadQueue()
    },
    async fetchUploadQueue() {
      if (!this.showUploadQueueDialog) {
        return
      }

      this.uploadQueueLoading = true
      try {
        const res = await getUploadQueue({
          history: this.uploadHistoryMode ? 1 : undefined,
          page: this.uploadQueuePagination.page,
          pageSize: this.uploadQueuePagination.pageSize
        })
        if (res.code === 0) {
          this.uploadQueueList = res.data.list || []
          this.uploadQueuePagination.total = res.data.total || 0
          this.$nextTick(() => {
            this.syncUploadQueueDialogTableHeight()
          })
        }
      } catch (error) {
        console.error('Failed to fetch upload queue:', error)
        this.$message.error('获取上传队列失败')
      } finally {
        this.uploadQueueLoading = false
      }
    },
    getUploadStatusType(status) {
      const map = {
        waiting: 'warning',
        uploading: 'primary',
        paused: 'info',
        completed: 'success',
        failed: 'danger',
        canceled: 'info'
      }
      return map[status] || 'info'
    },
    getUploadStatusText(status) {
      const map = {
        waiting: '等待中',
        uploading: '上传中',
        paused: '已暂停',
        completed: '已完成',
        failed: '失败',
        canceled: '已取消'
      }
      return map[status] || status
    },
    async handlePauseUploadTask(row) {
      try {
        const res = await pauseUploadTask(row.id)
        if (res.code === 0) {
          this.$message.success('任务已暂停')
          this.fetchUploadQueue()
        }
      } catch (error) {
        console.error('Pause upload task failed:', error)
        this.$message.error('暂停失败')
      }
    },
    async handleResumeUploadTask(row) {
      try {
        const res = await resumeUploadTask(row.id)
        if (res.code === 0) {
          this.$message.success('任务已恢复')
          this.fetchUploadQueue()
        }
      } catch (error) {
        console.error('Resume upload task failed:', error)
        this.$message.error('恢复失败')
      }
    },
    async handleCancelUploadTask(row) {
      try {
        const res = await cancelUploadTask(row.id)
        if (res.code === 0) {
          this.$message.success('任务已取消')
          this.fetchUploadQueue()
        }
      } catch (error) {
        console.error('Cancel upload task failed:', error)
        this.$message.error('取消失败')
      }
    },
    async clearUploadHistory() {
      try {
        await this.$confirm('确定从队列移除已结束的上传任务吗？上传历史会保留。', this.$t('common.warning'), { type: 'warning' })
        const res = await clearCompletedUploads()
        if (res.code === 0) {
          this.$message.success(`已清理 ${res.data.affected || 0} 条队列任务，历史保留`)
          this.fetchUploadQueue()
        }
      } catch (error) {
        console.error('Clear upload history failed:', error)
        if (error !== 'cancel' && error !== 'close') this.$message.error('清理上传历史失败')
      }
    },
    handlePreview(row) {
      this.previewPattern = { ...row }
      this.showPreviewDialog = true
    },
    getPatternDownloadFileName(row) {
      const downloadFileName = String(row?.downloadFileName || '').trim()
      if (downloadFileName) {
        return downloadFileName
      }

      const fileName = String(row?.fileName || '').trim()
      const name = String(row?.name || '').trim()
      const ext = this.getKnownPatternFileExtension(fileName)
      if (name) {
        return ext && !name.toLowerCase().endsWith(ext) ? `${name}${ext}` : name
      }
      return fileName || `pattern-${row?.id || Date.now()}`
    },
    async handleLocalDownload(row) {
      if (!row?.id) return
      if (this.localDownloadingIds.includes(row.id)) return

      this.localDownloadingIds = [...this.localDownloadingIds, row.id]
      try {
        const response = await downloadPatternFile(row.id)
        const fallbackName = this.getPatternDownloadFileName(row)
        const { filename, saved } = await saveResponseWithDialog(response, fallbackName, {
          description: '花型文件',
          mimeType: 'application/octet-stream',
          extensions: supportedPatternFileExtensions.map(ext => ext.slice(1))
        })
        if (saved === null) {
          return
        }
        this.$message.success(`已下载：${filename}`)
      } catch (error) {
        console.error('Download pattern file failed:', error)
        this.$message.error(this.getRequestErrorMessage(error, '下载花型文件失败'))
      } finally {
        this.localDownloadingIds = this.localDownloadingIds.filter(id => id !== row.id)
      }
    },
    async handleDownloadAllToLocal() {
      if (this.localDownloadingAll || this.pagination.total === 0) return

      this.localDownloadingAll = true
      try {
        const response = await downloadPatternFiles(this.getPatternQueryParams())
        const { filename, saved } = await saveResponseWithDialog(response, `${this.$i18n.locale === 'en-US' ? 'server-pattern-files' : '服务器花型文件'}-${Date.now()}.zip`, {
          description: '花型文件压缩包',
          mimeType: 'application/zip',
          extensions: ['zip']
        })
        if (saved === null) {
          return
        }
        this.$message.success(`已下载：${filename}`)
      } catch (error) {
        console.error('Download all pattern files failed:', error)
        this.$message.error(this.getRequestErrorMessage(error, '下载服务器花型文件失败'))
      } finally {
        this.localDownloadingAll = false
      }
    },
    async openEditDialog(row) {
      if (!row) {
        return
      }
      await this.fetchOrderNos()
      this.editForm = {
        id: row.id,
        name: row.name || '',
        patternType: row.patternType || '',
        stitches: Number(row.stitches || 0),
        unitPrice: Number(row.unitPrice || 0),
        orderNo: row.orderNo || ''
      }
      this.showEditDialog = true
    },
    async submitEdit() {
      const editName = String(this.editForm.name || '').trim()

      this.savingEdit = true
      try {
        const res = await updatePattern(this.editForm.id, {
          name: editName,
          patternType: this.editForm.patternType,
          stitches: Number(this.editForm.stitches || 0),
          unitPrice: Number(this.editForm.unitPrice || 0),
          orderNo: this.editForm.orderNo
        })
        if (res.code === 0) {
          this.$message.success('修改成功')
          this.showEditDialog = false
          this.fetchPatternTypes()
          this.fetchOrderNos()
          this.fetchData()
        }
      } catch (error) {
        console.error('Update pattern failed:', error)
        this.$message.error('修改失败')
      } finally {
        this.savingEdit = false
      }
    },
    async openBatchEditDialog() {
      await this.fetchOrderNos()
      this.batchEditForm = defaultBatchEditForm()
      this.showBatchEditDialog = true
    },
    async submitBatchEdit() {
      const payload = {
        ids: this.selectedRows.map(item => item.id)
      }

      const enabled = this.batchEditForm.enabled
      const values = this.batchEditForm.values
      if (enabled.patternType) payload.patternType = values.patternType || ''
      if (enabled.stitches) payload.stitches = Number(values.stitches || 0)
      if (enabled.unitPrice) payload.unitPrice = Number(values.unitPrice || 0)
      if (enabled.orderNo) payload.orderNo = values.orderNo || ''

      if (!enabled.patternType && !enabled.stitches && !enabled.unitPrice && !enabled.orderNo) {
        this.$message.warning('请至少勾选一个需要修改的字段')
        return
      }

      this.savingBatchEdit = true
      try {
        const res = await batchUpdatePatterns(payload)
        if (res.code === 0) {
          this.$message.success(`批量修改成功，影响 ${res.data.affected || 0} 条记录`)
          this.showBatchEditDialog = false
          this.fetchPatternTypes()
          this.fetchOrderNos()
          this.fetchData()
        }
      } catch (error) {
        console.error('Batch update patterns failed:', error)
        this.$message.error('批量修改失败')
      } finally {
        this.savingBatchEdit = false
      }
    },
    handleDownload(row) {
      if (this.isZeroSizePattern(row)) {
        this.showZeroSizeDownloadWarning([row])
        return
      }
      this.downloadPatternIds = [row.id]
      if (this.selectedPatternDeviceIds.length) { this.confirmDownload([...this.selectedPatternDeviceIds]); return }
      this.showDeviceDialog = true
      this.$nextTick(() => {
        this.applyPreferredDownloadTargets()
      })
    },
    handleBatchDownload() {
      const zeroSizeRows = this.getZeroSizePatterns(this.selectedRows)
      if (zeroSizeRows.length) {
        this.showZeroSizeDownloadWarning(zeroSizeRows)
        return
      }
      this.downloadPatternIds = this.selectedRows.map(r => r.id)
      if (this.selectedPatternDeviceIds.length) { this.confirmDownload([...this.selectedPatternDeviceIds]); return }
      this.showDeviceDialog = true
      this.$nextTick(() => {
        this.applyPreferredDownloadTargets()
      })
    },
    applyPreferredDownloadTargets() {
      const treeRef = this.$refs.deviceTree
      if (!treeRef) return
      const preferredDeviceIds = this.selectedPatternDeviceIds.length > 0
        ? this.selectedPatternDeviceIds
        : (this.deviceFilter.deviceIds.length > 0
          ? this.deviceFilter.deviceIds
          : (this.deviceFilter.deviceId ? [Number(this.deviceFilter.deviceId)] : []))
      treeRef.setCheckedKeys([])
      if (preferredDeviceIds.length > 0) {
        treeRef.setCheckedKeys(preferredDeviceIds.map(id => `device-${id}`))
      }
    },
    async confirmDownload(explicitIds = null) {
      if (this.downloadSubmitting) return
      const checkedNodes = this.$refs.deviceTree?.getCheckedNodes?.() || []
      const deviceIds = [...new Set(Array.isArray(explicitIds) ? explicitIds : checkedNodes.filter(n => n.type === 'device').map(n => n.id))]

      if (deviceIds.length === 0) {
        this.$message.warning('请选择要下发的设备')
        return
      }

      this.downloadSubmitting = true
      try {
        let res
        if (this.downloadPatternIds.length === 1) {
          res = await downloadToDevice(this.downloadPatternIds[0], deviceIds)
        } else {
          res = await batchDownload(this.downloadPatternIds, deviceIds)
        }

        if (res.code === 0) {
          this.$message.success(`已加入下发队列，共 ${this.downloadPatternIds.length} 个花型，目标 ${deviceIds.length} 台设备`)
          this.showDeviceDialog = false
        } else {
          this.$message.error(res.message || '下发失败')
        }
      } catch (error) {
        console.error('Download to device failed:', error)
        this.$message.error(this.getRequestErrorMessage(error, '下发失败'))
      } finally { this.downloadSubmitting = false }
    },
    handleDelete(row) {
      this.$confirm('确定要删除该花型文件吗？', this.$t('common.warning'), {
        confirmButtonText: this.$t('common.confirm'),
        cancelButtonText: this.$t('common.cancel'),
        type: 'warning'
      }).then(async () => {
        const loadingInstance = this.openDeleteLoading('正在删除花型文件...')
        try {
          const res = await deletePattern(row.id)
          if (res.code === 0) {
            this.$message.success(this.$t('common.success'))
            this.fetchData()
          } else {
            this.$message.error(res.message || '删除失败')
          }
        } catch (error) {
          console.error('Delete pattern failed:', error)
          this.$message.error('删除失败')
        } finally {
          loadingInstance.close()
        }
      }).catch(() => {})
    },
    handleBatchDelete() {
      this.$confirm(`确定要删除选中的 ${this.selectedRows.length} 个文件吗？`, this.$t('common.warning'), {
        confirmButtonText: this.$t('common.confirm'),
        cancelButtonText: this.$t('common.cancel'),
        type: 'warning'
      }).then(async () => {
        const loadingInstance = this.openDeleteLoading('正在批量删除花型文件...')
        try {
          await Promise.all(this.selectedRows.map(row => deletePattern(row.id)))
          this.$message.success(this.$t('common.success'))
          this.fetchData()
        } catch (error) {
          console.error('Batch delete patterns failed:', error)
          this.$message.error('批量删除失败')
        } finally {
          loadingInstance.close()
        }
      }).catch(() => {})
    }
  }
}
</script>

<style lang="scss" scoped>
.pattern-layout {
  display: flex;
  gap: 20px;
}

.pattern-side {
  width: 280px;
  flex-shrink: 0;
}

.pattern-main {
  flex: 1;
  min-width: 0;
}

.pattern-search-bar {
  overflow-x: auto;
  overflow-y: hidden;
}

.pattern-search-form {
  display: flex;
  align-items: center;
  flex-wrap: nowrap;
  gap: 8px;
  min-width: max-content;
}

.pattern-search-form ::v-deep .el-form-item {
  flex: 0 0 auto;
  margin-right: 0;
  margin-bottom: 0;
}

.pattern-search-form ::v-deep .el-input {
  width: 170px;
}

.pattern-search-form ::v-deep .pattern-date-range.el-date-editor {
  width: 235px;
}

.pattern-search-form ::v-deep .pattern-date-range .el-range-input {
  width: 82px;
}

.pattern-search-form ::v-deep .pattern-date-range .el-range-separator {
  width: 20px;
  padding: 0;
}

.action-group {
  display: flex;
  flex-wrap: wrap;
  gap: 10px;
}

.server-pattern-actions {
  flex-wrap: nowrap;
  align-items: center;
  gap: 8px;
}

.server-pattern-actions__group {
  flex: 1 1 auto;
  flex-wrap: nowrap;
  min-width: 0;
  gap: 6px;
}

.server-pattern-actions__group .el-button {
  flex: 0 0 auto;
  white-space: nowrap;
}

::v-deep .server-pattern-operation-column .cell {
  display: flex;
  align-items: center;
  justify-content: center;
  flex-wrap: nowrap;
  white-space: nowrap;
  gap: 8px;
}

::v-deep .server-pattern-operation-column .el-button {
  flex: 0 0 auto;
  margin-left: 0;
  padding-left: 0;
  padding-right: 0;
}

.danger-text {
  color: #F56C6C !important;
}

.conflict-dialog-intro {
  margin-bottom: 14px;
  color: #606266;
  line-height: 1.7;
}

.conflict-mode-group {
  display: flex;
  gap: 20px;
  margin-bottom: 16px;
}

.conflict-rename-list,
.conflict-overwrite-list {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.conflict-rename-item,
.conflict-overwrite-item {
  padding: 10px 12px;
  border-radius: 10px;
  background: #f7f8fa;
}

.conflict-rename-label {
  margin-bottom: 8px;
  color: #303133;
  font-size: 13px;
}

.device-file-card {
  margin-top: 18px;
}

.upload-area {
  width: 100%;

  ::v-deep .el-upload {
    width: 100%;
  }

  ::v-deep .el-upload-dragger {
    width: 100%;
  }
}

.upload-file-list {
  margin-top: 14px;
}

.upload-file-list__header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 8px;
  color: #909399;
  font-size: 12px;

  span:first-child {
    color: #303133;
    font-size: 14px;
    font-weight: 600;
  }
}

.upload-file-active-tag {
  margin-left: 8px;
}

.upload-file-list ::v-deep .upload-file-row-active > td {
  background: #ecf5ff;
}

.batch-tip {
  width: 100%;
  padding: 8px 10px;
  background: #f5f7fa;
  border-radius: 4px;
  color: #606266;
}

.batch-field-row {
  display: flex;
  align-items: center;
  gap: 12px;

  .el-checkbox {
    min-width: 52px;
  }

  .el-select,
  .el-input,
  .el-input-number {
    flex: 1;
  }
}

.inline-field-row {
  display: flex;
  align-items: center;
  gap: 10px;

  .el-select,
  .el-input {
    flex: 1;
  }
}

.device-file-toolbar {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 10px;
  margin-bottom: 12px;
}

.device-file-actions {
  margin-bottom: 12px;
  display: flex;
  flex-wrap: wrap;
  gap: 10px;
}

.upload-queue-actions {
  margin-bottom: 12px;
}

.dialog-tip {
  margin-top: 8px;
  color: #909399;
  font-size: 12px;
  line-height: 1.5;
}

.text-muted {
  color: #909399;
}

.pattern-match-tag {
  margin-left: 6px;
  vertical-align: middle;
}

.preview-container {
  .preview-placeholder {
    height: 200px;
    background: #f7fbff;
    border-radius: 8px;
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    color: #909399;
    margin-bottom: 20px;

    i {
      font-size: 60px;
      margin-bottom: 10px;
    }
  }
}

@media (max-width: 0px) {
  .pattern-layout {
    flex-direction: column;
    height: auto;
    min-height: 0;
  }

  .pattern-side {
    width: 100%;
  }

  .pattern-main {
    overflow: visible;
  }

  .pattern-main > .page-table-card {
    flex: none;
    min-height: auto;
    overflow: visible;
  }

  .pattern-main > .page-table-card ::v-deep .el-card__body {
    height: auto;
    overflow: visible;
  }

  .device-file-card {
    margin-top: 8px;
  }
}

@media (max-width: 0px) {
  .pattern-layout {
    gap: 8px;
  }

  .conflict-mode-group,
  .batch-field-row,
  .inline-field-row,
  .device-file-toolbar,
  .device-file-actions {
    align-items: stretch;
    flex-direction: column;
  }

  .batch-field-row .el-checkbox,
  .batch-field-row .el-select,
  .batch-field-row .el-input,
  .batch-field-row .el-input-number,
  .inline-field-row .el-select,
  .inline-field-row .el-input {
    width: 100%;
    min-width: 0;
  }

  .preview-container .preview-placeholder {
    height: 150px;
  }
}
</style>
