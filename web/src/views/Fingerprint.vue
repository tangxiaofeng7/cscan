<template>
  <div class="fingerprint-page">
    <!-- 常驻批量验证任务进度条 -->
    <div v-if="persistentTask" class="persistent-task-bar">
      <el-card shadow="hover" class="persistent-task-card">
        <div class="persistent-task-content">
          <div class="persistent-task-info">
            <el-icon :size="18" :class="persistentTask.status === 'running' ? 'rotating' : ''">
              <Loading v-if="persistentTask.status === 'running'" />
              <CircleCheck v-else-if="persistentTask.status === 'completed'" color="#67c23a" />
              <CircleClose v-else-if="persistentTask.status === 'failed'" color="#f56c6c" />
              <VideoPause v-else />
            </el-icon>
            <span class="persistent-task-title">
              {{ batchStatusTitle }}
            </span>
            <span class="persistent-task-url" :title="persistentTask.url">{{ persistentTask.url }}</span>
            <el-tag size="small" :type="getScopeTagType(persistentTask.scope)">{{ getScopeLabel(persistentTask.scope)
            }}</el-tag>
          </div>
          <div v-if="persistentTask.status === 'running'" class="persistent-task-progress">
            <el-progress
              :percentage="persistentTask.total > 0 ? Math.min(99, Math.floor(persistentTask.completed / persistentTask.total * 100)) : 0"
              :stroke-width="8" style="width: 280px;" />
            <span class="persistent-task-stat">{{ persistentTask.completed }}/{{ persistentTask.total || '?' }}</span>
          </div>
          <div v-else-if="persistentTask.status === 'completed'" class="persistent-task-result">
            <el-tag type="success" size="small">{{ $t('fingerprint.matchedCount', { count: persistentTask.matched || 0 }) }}</el-tag>
            <el-tag type="info" size="small" style="margin-left: 4px;">{{ $t('fingerprint.totalScanned', { count: persistentTask.total || 0 }) }}</el-tag>
          </div>
          <div class="persistent-task-actions">
            <el-button v-if="persistentTask.status === 'running'" type="danger" size="small" text
              @click="handleStopBatchValidate">
              {{ $t('fingerprint.stopValidate') }}
            </el-button>
            <el-button v-if="persistentTask.status === 'completed' || persistentTask.status === 'stopped'"
              type="primary" size="small" @click="showBatchResultDialog">
              {{ $t('fingerprint.results') }}
            </el-button>
            <el-button type="info" size="small" text @click="dismissPersistentTask">
              <el-icon>
                <Close />
              </el-icon>
            </el-button>
          </div>
        </div>
      </el-card>
    </div>

    <div class="tabs-with-action">
      <el-tabs v-model="activeTab" @tab-change="handleTabChange" class="flex-grow-tabs">
        <!-- 内置指纹 -->
        <el-tab-pane :label="$t('fingerprint.builtinFingerprint')" name="builtin">
          <ReadFailure v-if="builtinFailed" @retry="loadBuiltinFingerprints" />
          <el-card v-else>
            <template #header>
              <div class="card-header">
                <span>{{ $t('fingerprint.wappalyzerBuiltinLib') }}</span>
                <span class="card-header-hint">
                  {{ $t('fingerprint.totalFingerprints', { count: stats.builtin || 0 }) }}
                </span>
                <div class="header-actions">
                  <el-button size="small" @click="showBuiltinImportDialog">
                    <el-icon>
                      <Upload />
                    </el-icon>{{ $t('fingerprint.importFingerprint') }}
                  </el-button>
                  <el-dropdown @command="handleSyncCommand">
                    <el-button type="primary" size="small" :loading="syncLoading">
                      <el-icon>
                        <Refresh />
                      </el-icon>{{ $t('fingerprint.syncFingerprint') }}<el-icon
                        class="el-icon--right"><arrow-down /></el-icon>
                    </el-button>
                    <template #dropdown>
                      <el-dropdown-menu>
                        <el-dropdown-item command="sync">{{ $t('fingerprint.incrementalSync') }}</el-dropdown-item>
                        <el-dropdown-item command="force">{{ $t('fingerprint.forceResync') }}</el-dropdown-item>
                      </el-dropdown-menu>
                    </template>
                  </el-dropdown>
                </div>
              </div>
            </template>
            <p class="tip-text">
              {{ $t('fingerprint.builtinTip') }}
            </p>
            <!-- 筛选条件 -->
            <el-form :inline="true" class="filter-form">
              <el-form-item :label="$t('fingerprint.category')">
                <el-select v-model="builtinFilter.category" :placeholder="$t('fingerprint.allCategories')" clearable
                  style="width: 150px" @change="loadBuiltinFingerprints">
                  <el-option v-for="cat in categories" :key="cat" :label="cat" :value="cat" />
                </el-select>
              </el-form-item>
              <el-form-item :label="$t('fingerprint.search')">
                <el-input v-model="builtinFilter.keyword" :placeholder="$t('fingerprint.appName')" clearable
                  style="width: 180px" @keyup.enter="loadBuiltinFingerprints" />
              </el-form-item>
              <el-form-item>
                <el-button type="primary" @click="loadBuiltinFingerprints">{{ $t('fingerprint.search') }}</el-button>
              </el-form-item>
            </el-form>
            <!-- 统计信息 -->
            <div class="stats-bar">
              <el-tag type="success" size="small">{{ $t('fingerprint.enabled') }}: {{ stats.enabled || 0 }}</el-tag>
              <el-tag type="info" size="small">{{ $t('fingerprint.passive') }}: {{ stats.passive || 0 }}</el-tag>
              <el-tag type="warning" size="small">{{ $t('fingerprint.active') }}: {{ stats.active || 0 }}</el-tag>
              <el-tag size="small">{{ $t('fingerprint.builtinTotal') }}: {{ stats.builtin || 0 }}</el-tag>
              <el-tag type="info" size="small" effect="plain">{{ $t('fingerprint.customTotal') }}: {{ stats.custom || 0
              }}</el-tag>
            </div>
            <!-- 指纹列表 -->
            <el-table :data="builtinFingerprints" stripe v-loading="builtinLoading" v-fit-table max-height="var(--list-height, 55dvh)">
              <el-table-column prop="name" :label="$t('fingerprint.appName')" width="200">
                <template #default="{ row }">
                  <el-tooltip :content="row.name" :trigger="['focus', 'hover']" :trigger-keys="[]" popper-class="full-text-tip">
                    <span class="fingerprint-name" tabindex="0">{{ row.name }}</span>
                  </el-tooltip>
                </template>
              </el-table-column>
              <el-table-column prop="category" :label="$t('fingerprint.category')" width="250" show-overflow-tooltip />
              <el-table-column prop="website" :label="$t('fingerprint.website')" min-width="200" show-overflow-tooltip>
                <template #default="{ row }">
                  <a v-if="row.website" :href="row.website" target="_blank" rel="noopener noreferrer" class="link-primary">{{ row.website }}</a>
                  <span v-else>-</span>
                </template>
              </el-table-column>
              <el-table-column :label="$t('fingerprint.matchRules')" min-width="250">
                <template #default="{ row }">
                  <el-tag v-if="row.headers && Object.keys(row.headers).length" size="small"
                    style="margin-right: 3px">Headers</el-tag>
                  <el-tag v-if="row.cookies && Object.keys(row.cookies).length" size="small"
                    style="margin-right: 3px">Cookies</el-tag>
                  <el-tag v-if="row.html && row.html.length" size="small" style="margin-right: 3px">HTML</el-tag>
                  <el-tag v-if="row.scripts && row.scripts.length" size="small"
                    style="margin-right: 3px">Scripts</el-tag>
                  <el-tag v-if="row.scriptSrc && row.scriptSrc.length" size="small"
                    style="margin-right: 3px">ScriptSrc</el-tag>
                  <el-tag v-if="row.js && Object.keys(row.js).length" size="small" style="margin-right: 3px">JS</el-tag>
                  <el-tag v-if="row.meta && Object.keys(row.meta).length" size="small"
                    style="margin-right: 3px">Meta</el-tag>
                  <el-tag v-if="row.css && row.css.length" size="small" style="margin-right: 3px">CSS</el-tag>
                  <el-tag v-if="row.url && row.url.length" size="small" style="margin-right: 3px">URL</el-tag>
                  <el-tag v-if="row.dom" size="small" style="margin-right: 3px">DOM</el-tag>
                  <span v-if="!hasAnyRule(row)" class="text-secondary">-</span>
                </template>
              </el-table-column>
              <el-table-column prop="enabled" :label="$t('fingerprint.status')" width="80">
                <template #default="{ row }">
                  <el-switch v-model="row.enabled" @change="handleToggleEnabled(row)" size="small"
                    :loading="updating.has(row)" :aria-label="(row.name || row.serviceName || row.id) + ' ' + t('common.status')" />
                  <ActionMark :show="actions.has(row)" />
                </template>
              </el-table-column>
              <el-table-column :label="$t('fingerprint.operation')" width="120" fixed="right">
                <template #default="{ row }">
                  <el-button type="success" link size="small" @click="showValidateDialog(row)">{{
                    $t('fingerprint.validate') }}</el-button>
                  <el-button type="primary" link size="small" @click="showFingerprintDetail(row)">{{
                    $t('fingerprint.view') }}</el-button>
                </template>
              </el-table-column>
            </el-table>
            <el-pagination v-model:current-page="builtinPagination.page" v-model:page-size="builtinPagination.pageSize"
              :total="builtinPagination.total" :page-sizes="[20, 50, 100]" layout="total, sizes, prev, pager, next"
              class="pagination" @size-change="loadBuiltinFingerprints" @current-change="loadBuiltinFingerprints" />
          </el-card>
        </el-tab-pane>

        <!-- 自定义指纹 -->
        <el-tab-pane :label="$t('fingerprint.customFingerprint')" name="custom">
          <ReadFailure v-if="customFailed" @retry="loadCustomFingerprints" />
          <el-card v-else>
            <template #header>
              <div class="card-header">
                <span>{{ $t('fingerprint.customFingerprintRules') }}</span>
                <span class="card-header-hint">
                  {{ $t('fingerprint.totalRules', { count: customPagination.total || 0 }) }}
                </span>
                <div class="header-actions">
                  <el-dropdown @command="handleBatchEnabledCommand">
                    <el-button size="small" :loading="batchEnabledLoading">
                      <el-icon>
                        <Operation />
                      </el-icon>{{ $t('fingerprint.batchOperation') }}<el-icon
                        class="el-icon--right"><arrow-down /></el-icon>
                    </el-button>
                    <template #dropdown>
                      <el-dropdown-menu>
                        <el-dropdown-item command="enableAll">{{ $t('fingerprint.enableAll') }}</el-dropdown-item>
                        <el-dropdown-item command="disableAll">{{ $t('fingerprint.disableAll') }}</el-dropdown-item>
                      </el-dropdown-menu>
                    </template>
                  </el-dropdown>
                  <el-button type="danger" size="small" plain @click="handleClearCustomFingerprints">
                    <el-icon>
                      <Delete />
                    </el-icon>{{ $t('fingerprint.clear') }}
                  </el-button>
                  <el-button size="small" @click="handleExportFingerprints" :loading="exportLoading" :disabled="!customReady">
                    <el-icon>
                      <Download />
                    </el-icon>{{ $t('fingerprint.exportFingerprint') }}
                  </el-button>
                  <el-button size="small" @click="showImportDialog">
                    <el-icon>
                      <Upload />
                    </el-icon>{{ $t('fingerprint.importFingerprint') }}
                  </el-button>
                  <el-button type="primary" size="small" @click="showFingerprintForm()">
                    <el-icon>
                      <Plus />
                    </el-icon>{{ $t('fingerprint.addFingerprint') }}
                  </el-button>
                </div>
              </div>
            </template>

            <!-- 筛选条件 -->
            <el-form :inline="true" class="filter-form">
              <el-form-item :label="$t('fingerprint.search')">
                <el-input v-model="customFilter.keyword" :placeholder="$t('fingerprint.appNameOrId')" clearable
                  style="width: 200px" @keyup.enter="loadCustomFingerprints" />
              </el-form-item>
              <el-form-item :label="$t('fingerprint.status')">
                <el-select v-model="customFilter.enabled" :placeholder="$t('fingerprint.allStatus')" clearable
                  style="width: 100px" @change="loadCustomFingerprints">
                  <el-option :label="$t('fingerprint.enabled')" :value="true" />
                  <el-option :label="$t('common.disabled')" :value="false" />
                </el-select>
              </el-form-item>
              <el-form-item>
                <el-button type="primary" @click="loadCustomFingerprints">{{ $t('fingerprint.search') }}</el-button>
                <el-button @click="resetCustomFilter">{{ $t('fingerprint.reset') }}</el-button>
              </el-form-item>
            </el-form>
            <el-table :data="customFingerprints" stripe v-loading="customLoading" v-fit-table max-height="var(--list-height, 55dvh)">
              <el-table-column prop="id" :label="$t('fingerprint.id')" width="220">
                <template #default="{ row }">
                  <el-tooltip :content="$t('fingerprint.clickToCopy')" placement="top">
                    <button type="button" class="fingerprint-id" :aria-label="t('common.copy') + ' ' + row.id"
                      @click="clipboard.copy(row.id, row.id)">{{ clipboard.has(row.id) ? t('feedback.copied') : row.id }}</button>
                  </el-tooltip>
                </template>
              </el-table-column>
              <el-table-column prop="name" :label="$t('fingerprint.appName')" width="180" />
              <el-table-column prop="type" :label="$t('fingerprint.type')" width="100">
                <template #default="{ row }">
                  <el-tag v-if="row.type === 'active'" type="warning" size="small">{{ $t('fingerprint.active')
                  }}</el-tag>
                  <el-tag v-else type="info" size="small">{{ $t('fingerprint.passive') }}</el-tag>
                </template>
              </el-table-column>
              <el-table-column :label="$t('fingerprint.matchRules')" min-width="300">
                <template #default="{ row }">
                  <template v-if="row.type === 'active' && row.activePaths && row.activePaths.length">
                    <el-tag size="small" type="success">{{ row.activePaths.length }}{{ $t('fingerprint.paths')
                    }}</el-tag>
                    <span class="hint-secondary" style="margin-left: 5px">{{ row.activePaths[0] }}{{
                      row.activePaths.length > 1 ? '...' : '' }}</span>
                  </template>
                  <template v-else-if="row.rule">
                    <el-tag size="small" type="warning">{{ $t('fingerprint.customRule') }}</el-tag>
                    <span class="hint-secondary" style="margin-left: 5px">{{ truncateRule(row.rule) }}</span>
                  </template>
                  <template v-else>
                    <el-tag v-if="row.headers && Object.keys(row.headers).length" size="small"
                      style="margin-right: 3px">Headers</el-tag>
                    <el-tag v-if="row.cookies && Object.keys(row.cookies).length" size="small"
                      style="margin-right: 3px">Cookies</el-tag>
                    <el-tag v-if="row.html && row.html.length" size="small" style="margin-right: 3px">HTML</el-tag>
                    <el-tag v-if="row.scripts && row.scripts.length" size="small"
                      style="margin-right: 3px">Scripts</el-tag>
                    <el-tag v-if="row.meta && Object.keys(row.meta).length" size="small"
                      style="margin-right: 3px">Meta</el-tag>
                  </template>
                </template>
              </el-table-column>
              <el-table-column prop="enabled" :label="$t('fingerprint.status')" width="80">
                <template #default="{ row }">
                  <el-switch v-model="row.enabled" @change="handleToggleEnabled(row)" size="small"
                    :loading="updating.has(row)" :aria-label="(row.name || row.serviceName || row.id) + ' ' + t('common.status')" />
                  <ActionMark :show="actions.has(row)" />
                </template>
              </el-table-column>
              <el-table-column :label="$t('fingerprint.operation')" width="250">
                <template #default="{ row }">
                  <el-button type="success" link size="small" @click="showValidateDialog(row)">{{
                    $t('fingerprint.validate') }}</el-button>
                  <el-button type="warning" link size="small" @click="showMatchAssetsDialog(row)">{{
                    $t('fingerprint.matchAssets') }}</el-button>
                  <el-button type="primary" link size="small" @click="showFingerprintForm(row)">{{
                    $t('fingerprint.edit') }}</el-button>
                  <el-button type="danger" link size="small" @click="handleDeleteFingerprint(row)">{{
                    $t('fingerprint.delete') }}</el-button>
                </template>
              </el-table-column>
            </el-table>
            <el-pagination v-model:current-page="customPagination.page" v-model:page-size="customPagination.pageSize"
              :total="customPagination.total" :page-sizes="[20, 50, 100]" layout="total, sizes, prev, pager, next"
              class="pagination" @size-change="loadCustomFingerprints" @current-change="loadCustomFingerprints" />
          </el-card>
        </el-tab-pane>

        <!-- 主动扫描指纹 -->
        <el-tab-pane :label="$t('fingerprint.activeFingerprint')" name="activeFingerprint">
          <ReadFailure v-if="activeFingerprintFailed" @retry="loadActiveFingerprints" />
          <el-card v-else>
            <template #header>
              <div class="card-header">
                <span>{{ $t('fingerprint.activeFingerprintRules') }}</span>
                <span class="card-header-hint">
                  {{ $t('fingerprint.totalRules', { count: activeFingerprintStats.total || 0 }) }}
                </span>
                <div class="header-actions">
                  <el-button type="danger" size="small" plain @click="handleClearActiveFingerprints">
                    <el-icon>
                      <Delete />
                    </el-icon>{{ $t('fingerprint.clear') }}
                  </el-button>
                  <el-button size="small" @click="handleExportActiveFingerprints"
                    :loading="activeExportLoading">
                    <el-icon>
                      <Download />
                    </el-icon>{{ $t('fingerprint.exportYaml') }}
                  </el-button>
                  <el-button size="small" @click="showActiveImportDialog">
                    <el-icon>
                      <Upload />
                    </el-icon>{{ $t('fingerprint.importYaml') }}
                  </el-button>
                  <el-button type="primary" size="small" @click="showActiveFingerprintForm()">
                    <el-icon>
                      <Plus />
                    </el-icon>{{ $t('fingerprint.addRule') }}
                  </el-button>
                </div>
              </div>
            </template>
            <p class="tip-text">
              {{ $t('fingerprint.activeTip') }}
              <br />
              <span class="text-warning">{{ $t('fingerprint.activeRelatedTip') }}</span>
            </p>
            <!-- 筛选条件 -->
            <el-form :inline="true" class="filter-form">
              <el-form-item :label="$t('fingerprint.search')">
                <el-input v-model="activeFingerprintFilter.keyword" :placeholder="$t('fingerprint.appName')" clearable
                  style="width: 200px" @keyup.enter="loadActiveFingerprints" />
              </el-form-item>
              <el-form-item :label="$t('fingerprint.status')">
                <el-select v-model="activeFingerprintFilter.enabled" :placeholder="$t('fingerprint.allStatus')"
                  clearable style="width: 100px" @change="loadActiveFingerprints">
                  <el-option :label="$t('fingerprint.enabled')" :value="true" />
                  <el-option :label="$t('common.disabled')" :value="false" />
                </el-select>
              </el-form-item>
              <el-form-item>
                <el-button type="primary" @click="loadActiveFingerprints">{{ $t('fingerprint.search') }}</el-button>
                <el-button @click="resetActiveFingerprintFilter">{{ $t('fingerprint.reset') }}</el-button>
              </el-form-item>
            </el-form>
            <!-- 统计信息 -->
            <div class="stats-bar">
              <el-tag type="success" size="small">{{ $t('fingerprint.enabled') }}: {{ activeFingerprintStats.enabled ||
                0
              }}</el-tag>
              <el-tag size="small">{{ $t('fingerprint.total') }}: {{ activeFingerprintStats.total || 0 }}</el-tag>
            </div>
            <!-- 主动指纹列表 -->
            <el-table :data="activeFingerprints" stripe v-loading="activeFingerprintLoading" v-fit-table max-height="var(--list-height, 55dvh)">
              <el-table-column prop="name" :label="$t('fingerprint.appName')" width="200" />
              <el-table-column :label="$t('fingerprint.probePaths')" min-width="300">
                <template #default="{ row }">
                  <div class="paths-preview">
                    <el-tag v-for="(path, idx) in (row.paths || []).slice(0, 3)" :key="idx" size="small"
                      style="margin-right: 5px; margin-bottom: 3px">
                      {{ path }}
                    </el-tag>
                    <el-tag v-if="row.paths && row.paths.length > 3" size="small" type="info">
                      +{{ row.paths.length - 3 }}
                    </el-tag>
                  </div>
                </template>
              </el-table-column>
              <el-table-column :label="$t('fingerprint.relatedPassive')" width="150">
                <template #default="{ row }">
                  <el-tag v-if="row.relatedCount > 0" type="success" size="small">
                    {{ $t('fingerprint.relatedCount', { count: row.relatedCount }) }}
                  </el-tag>
                  <el-tag v-else type="info" size="small">{{ $t('fingerprint.noRelated') }}</el-tag>
                </template>
              </el-table-column>
              <el-table-column prop="enabled" :label="$t('fingerprint.status')" width="80">
                <template #default="{ row }">
                  <el-switch v-model="row.enabled" @change="handleToggleActiveFingerprintEnabled(row)" size="small"
                    :loading="updating.has(row)" :aria-label="(row.name || row.serviceName || row.id) + ' ' + t('common.status')" />
                  <ActionMark :show="actions.has(row)" />
                </template>
              </el-table-column>
              <el-table-column :label="$t('fingerprint.operation')" width="200">
                <template #default="{ row }">
                  <el-button type="success" link size="small" @click="showActiveValidateDialog(row)">{{
                    $t('fingerprint.validate') }}</el-button>
                  <el-button type="info" link size="small" @click="showActiveFingerprintDetail(row)">{{
                    $t('fingerprint.detail') }}</el-button>
                  <el-button type="primary" link size="small" @click="showActiveFingerprintForm(row)">{{
                    $t('fingerprint.edit') }}</el-button>
                  <el-button type="danger" link size="small" @click="handleDeleteActiveFingerprint(row)">{{
                    $t('fingerprint.delete') }}</el-button>
                </template>
              </el-table-column>
            </el-table>
            <el-pagination v-model:current-page="activeFingerprintPagination.page"
              v-model:page-size="activeFingerprintPagination.pageSize" :total="activeFingerprintPagination.total"
              :page-sizes="[20, 50, 100]" layout="total, sizes, prev, pager, next" class="pagination"
              @size-change="loadActiveFingerprints" @current-change="loadActiveFingerprints" />
          </el-card>
        </el-tab-pane>

        <!-- HTTP映射 -->
        <el-tab-pane :label="$t('fingerprint.httpMapping')" name="httpServiceMapping">
          <el-tabs v-model="httpServiceSubTab" type="card" @tab-change="handleHttpServiceSubTabChange">
            <!-- 服务映射 -->
            <el-tab-pane :label="$t('fingerprint.serviceMapping')" name="serviceMapping">
              <ReadFailure v-if="httpServiceFailed" @retry="loadHttpServiceMappings" />
              <el-card v-else>
                <template #header>
                  <div class="card-header">
                    <span>{{ $t('fingerprint.serviceMappingConfig') }}</span>
                    <div class="header-actions">
                      <el-button size="small" @click="handleExportHttpService">
                        <el-icon>
                          <Download />
                        </el-icon>{{ $t('fingerprint.export') }}
                      </el-button>
                      <el-button size="small" @click="showHttpServiceImportDialog">
                        <el-icon>
                          <Upload />
                        </el-icon>{{ $t('fingerprint.import') }}
                      </el-button>
                      <el-button type="primary" size="small" @click="showHttpServiceMappingForm()">
                        <el-icon>
                          <Plus />
                        </el-icon>{{ $t('fingerprint.addMapping') }}
                      </el-button>
                    </div>
                  </div>
                </template>
                <p class="tip-text">
                  {{ $t('fingerprint.serviceMappingTip') }}
                  <br />
                  <span class="text-warning">{{ $t('fingerprint.serviceMappingNote') }}</span>
                </p>
                <!-- 筛选条件 -->
                <el-form :inline="true" class="filter-form">
                  <el-form-item :label="$t('fingerprint.type')">
                    <el-select v-model="httpServiceFilter.isHttp" :placeholder="$t('fingerprint.allTypes')" clearable
                      style="width: 150px" @change="loadHttpServiceMappings">
                      <el-option :label="$t('fingerprint.httpService')" :value="true" />
                      <el-option :label="$t('fingerprint.nonHttpService')" :value="false" />
                    </el-select>
                  </el-form-item>
                  <el-form-item :label="$t('fingerprint.search')">
                    <el-input v-model="httpServiceFilter.keyword" :placeholder="$t('fingerprint.serviceName')" clearable
                      style="width: 180px" @keyup.enter="loadHttpServiceMappings" />
                  </el-form-item>
                  <el-form-item>
                    <el-button type="primary" @click="loadHttpServiceMappings">{{ $t('fingerprint.search')
                    }}</el-button>
                  </el-form-item>
                </el-form>
                <!-- 统计信息 -->
                <div class="stats-bar">
                  <el-tag type="success" size="small">{{ $t('fingerprint.httpService') }}: {{ httpServiceStats.httpCount
                    || 0
                  }}</el-tag>
                  <el-tag type="info" size="small">{{ $t('fingerprint.nonHttpService') }}: {{
                    httpServiceStats.nonHttpCount || 0
                  }}</el-tag>
                  <el-tag size="small">{{ $t('fingerprint.total') }}: {{ httpServiceStats.total || 0 }}</el-tag>
                </div>
                <!-- 映射列表 -->
                <el-table :data="httpServiceMappings" stripe v-loading="httpServiceLoading" v-fit-table max-height="var(--list-height, 55dvh)">
                  <el-table-column prop="serviceName" :label="$t('fingerprint.serviceName')" width="180" />
                  <el-table-column prop="isHttp" :label="$t('fingerprint.serviceType')" :width="locale === 'en-US' ? 180 : 120">
                    <template #default="{ row }">
                      <el-tag :type="row.isHttp ? 'success' : 'info'" size="small">
                        {{ row.isHttp ? $t('fingerprint.httpService') : $t('fingerprint.nonHttpService') }}
                      </el-tag>
                    </template>
                  </el-table-column>
                  <el-table-column prop="description" :label="$t('fingerprint.description')" min-width="200" />
                  <el-table-column prop="enabled" :label="$t('fingerprint.status')" width="80">
                    <template #default="{ row }">
                      <el-switch v-model="row.enabled" @change="handleToggleHttpServiceEnabled(row)" size="small"
                        :loading="updating.has(row)" :aria-label="(row.name || row.serviceName || row.id) + ' ' + t('common.status')" />
                      <ActionMark :show="actions.has(row)" />
                    </template>
                  </el-table-column>
                  <el-table-column :label="$t('fingerprint.operation')" width="120">
                    <template #default="{ row }">
                      <el-button type="primary" link size="small" @click="showHttpServiceMappingForm(row)">{{
                        $t('fingerprint.edit') }}</el-button>
                      <el-button type="danger" link size="small" @click="handleDeleteHttpServiceMapping(row)">{{
                        $t('fingerprint.delete') }}</el-button>
                    </template>
                  </el-table-column>
                </el-table>
                <el-pagination v-model:current-page="httpServicePagination.page"
                  v-model:page-size="httpServicePagination.pageSize" :total="httpServicePagination.total"
                  :page-sizes="[10, 20, 50, 100]" layout="total, sizes, prev, pager, next" class="pagination"
                  @size-change="loadHttpServiceMappings" @current-change="loadHttpServiceMappings" />
              </el-card>
            </el-tab-pane>

            <!-- Web端口设置 -->
            <el-tab-pane :label="$t('fingerprint.portMapping')" name="webPorts">
              <ReadFailure v-if="webPortsFailed" @retry="loadWebPortsConfig" />
              <el-card v-else :inert="!webPortsReady">
                <template #header>
                  <div class="card-header">
                    <span>{{ $t('fingerprint.portConfig') }}</span>
                    <div class="header-actions">
                      <el-button size="small" :disabled="webPortsSaving" @click="handleExportHttpService">
                        <el-icon>
                          <Download />
                        </el-icon>{{ $t('fingerprint.export') }}
                      </el-button>
                      <el-button size="small" :disabled="webPortsSaving" @click="showHttpServiceImportDialog">
                        <el-icon>
                          <Upload />
                        </el-icon>{{ $t('fingerprint.import') }}
                      </el-button>
                      <InlineFeedback v-bind="portStatus" />
                      <el-button type="primary" size="small" @click="handleSaveWebPortsConfig" :disabled="!webPortsReady"
                        :loading="webPortsSaving">
                        <el-icon>
                          <Check />
                        </el-icon>{{ t(portError ? 'feedback.saveAgain' : 'fingerprint.saveConfig') }}
                      </el-button>
                    </div>
                  </div>
                </template>
                <p class="tip-text">
                  {{ $t('fingerprint.portConfigTip') }}
                  <br />
                  <span class="text-warning">{{ $t('fingerprint.portConfigNote') }}</span>
                </p>

                <el-form :model="webPortsConfig" label-width="120px" v-loading="webPortsLoading" :disabled="webPortsSaving" class="web-ports-form">
                  <el-divider content-position="left">{{ $t('fingerprint.webPorts') }}</el-divider>

                  <el-form-item :label="$t('fingerprint.httpPorts')">
                    <div class="ports-input-wrapper">
                      <el-input v-model="webPortsConfig.httpPortsText" type="textarea" :rows="4"
                        :placeholder="$t('fingerprint.httpPortsPlaceholder')" />
                      <div class="ports-count">
                        {{ $t('fingerprint.totalPorts', { count: parsePortsCount(webPortsConfig.httpPortsText) }) }}
                      </div>
                    </div>
                    <div class="form-tip">{{ $t('fingerprint.commonHttpPorts') }}</div>
                  </el-form-item>

                  <el-form-item :label="$t('fingerprint.httpsPorts')">
                    <div class="ports-input-wrapper">
                      <el-input v-model="webPortsConfig.httpsPortsText" type="textarea" :rows="3"
                        :placeholder="$t('fingerprint.httpsPortsPlaceholder')" />
                      <div class="ports-count">
                        {{ $t('fingerprint.totalPorts', { count: parsePortsCount(webPortsConfig.httpsPortsText) }) }}
                      </div>
                    </div>
                    <div class="form-tip">{{ $t('fingerprint.commonHttpsPorts') }}</div>
                  </el-form-item>

                  <el-divider content-position="left">{{ $t('fingerprint.nonWebPorts') }}</el-divider>

                  <el-form-item :label="$t('fingerprint.nonHttpPorts')">
                    <div class="ports-input-wrapper">
                      <el-input v-model="webPortsConfig.nonHttpPortsText" type="textarea" :rows="5"
                        :placeholder="$t('fingerprint.nonHttpPortsPlaceholder')" />
                      <div class="ports-count">
                        {{ $t('fingerprint.totalPorts', { count: parsePortsCount(webPortsConfig.nonHttpPortsText) }) }}
                      </div>
                    </div>
                    <div class="form-tip">
                      {{ $t('fingerprint.commonNonHttpPorts') }}
                    </div>
                  </el-form-item>
                </el-form>
              </el-card>
            </el-tab-pane>
          </el-tabs>
        </el-tab-pane>
      </el-tabs>
      <div class="tabs-action-buttons">
        <el-button type="primary" plain size="small" @click="showBatchValidateDialog">
          <el-icon>
            <Search />
          </el-icon>{{ $t('fingerprint.batchValidate') }}
        </el-button>
      </div>
    </div>

    <AppDrawer v-model="detailDialogVisible" :title="currentFingerprint.name || $t('fingerprint.fingerprintDetail')"
      size="900px" read-only>
      <el-descriptions :column="2" border size="small" style="margin-bottom: 15px">
        <el-descriptions-item :label="$t('fingerprint.appName')">{{ currentFingerprint.name }}</el-descriptions-item>
        <el-descriptions-item :label="$t('fingerprint.category')">{{ currentFingerprint.category
        }}</el-descriptions-item>
        <el-descriptions-item :label="$t('fingerprint.website')" :span="2">
          <a v-if="currentFingerprint.website" :href="currentFingerprint.website" target="_blank" rel="noopener noreferrer"
            class="link-primary">{{
              currentFingerprint.website }}</a>
          <span v-else>-</span>
        </el-descriptions-item>
        <el-descriptions-item :label="$t('fingerprint.description')" :span="2">{{ currentFingerprint.description || '-'
        }}</el-descriptions-item>
        <el-descriptions-item :label="$t('fingerprint.cpe')" :span="2" v-if="currentFingerprint.cpe">{{
          currentFingerprint.cpe }}</el-descriptions-item>
      </el-descriptions>

      <el-divider content-position="left">{{ $t('fingerprint.matchRules') }}</el-divider>

      <div class="match-logic-tip">
        <el-alert type="info" :closable="false" show-icon>
          <template #title>
            <span>{{ $t('fingerprint.matchLogic') }}：<strong>{{ $t('fingerprint.matchLogicTip') }}</strong></span>
          </template>
          <template #default>
            <div class="hint-secondary" style="margin-top: 5px">
              {{ $t('fingerprint.matchLogicExample') }}
            </div>
          </template>
        </el-alert>
      </div>

      <div v-if="!hasAnyRule(currentFingerprint)" class="no-rules">
        <el-empty :description="$t('fingerprint.noRules')" :image-size="60" />
      </div>

      <div class="rules-container" v-else>
        <!-- ARL格式规则 -->
        <div class="rule-section" v-if="currentFingerprint.rule">
          <div class="rule-title"><el-tag size="small" type="warning">{{ $t('fingerprint.customRule') }}</el-tag> {{
            $t('fingerprint.simplifiedSyntax') }}</div>
          <pre class="rule-content">{{ currentFingerprint.rule }}</pre>
          <div class="rule-help">
            <p>{{ $t('fingerprint.syntaxHelp') }}：</p>
            <ul>
              <li><code>body="xxx"</code> - {{ $t('fingerprint.bodyMatch') }}</li>
              <li><code>title="xxx"</code> - {{ $t('fingerprint.titleMatch') }}</li>
              <li><code>header="xxx"</code> - {{ $t('fingerprint.headerMatch') }}</li>
              <li><code>server="xxx"</code> - {{ $t('fingerprint.serverMatch') }}</li>
              <li><code>&&</code> - {{ $t('fingerprint.andLogic') }}</li>
              <li><code>||</code> - {{ $t('fingerprint.orLogic') }}</li>
            </ul>
          </div>
        </div>

        <div class="rule-section" v-if="currentFingerprint.headers && Object.keys(currentFingerprint.headers).length">
          <div class="rule-title"><el-tag size="small" type="primary">Headers</el-tag> {{
            $t('fingerprint.httpHeaderMatch')
          }}</div>
          <pre class="rule-content">{{ JSON.stringify(currentFingerprint.headers, null, 2) }}</pre>
        </div>

        <div class="rule-section" v-if="currentFingerprint.cookies && Object.keys(currentFingerprint.cookies).length">
          <div class="rule-title"><el-tag size="small" type="primary">Cookies</el-tag> {{ $t('fingerprint.cookieMatch')
          }}
          </div>
          <pre class="rule-content">{{ JSON.stringify(currentFingerprint.cookies, null, 2) }}</pre>
        </div>

        <div class="rule-section" v-if="currentFingerprint.html && currentFingerprint.html.length">
          <div class="rule-title"><el-tag size="small" type="success">HTML</el-tag> {{ $t('fingerprint.htmlMatch') }}
          </div>
          <pre class="rule-content">{{ currentFingerprint.html.join('\n') }}</pre>
        </div>

        <div class="rule-section" v-if="currentFingerprint.scripts && currentFingerprint.scripts.length">
          <div class="rule-title"><el-tag size="small" type="warning">Scripts</el-tag> {{ $t('fingerprint.scriptMatch')
          }}
          </div>
          <pre class="rule-content">{{ currentFingerprint.scripts.join('\n') }}</pre>
        </div>

        <div class="rule-section" v-if="currentFingerprint.scriptSrc && currentFingerprint.scriptSrc.length">
          <div class="rule-title"><el-tag size="small" type="warning">ScriptSrc</el-tag> {{
            $t('fingerprint.scriptSrcMatch')
          }}</div>
          <pre class="rule-content">{{ currentFingerprint.scriptSrc.join('\n') }}</pre>
        </div>

        <div class="rule-section" v-if="currentFingerprint.js && Object.keys(currentFingerprint.js).length">
          <div class="rule-title"><el-tag size="small" type="danger">JS</el-tag> {{ $t('fingerprint.jsVarMatch') }}
          </div>
          <pre class="rule-content">{{ JSON.stringify(currentFingerprint.js, null, 2) }}</pre>
        </div>

        <div class="rule-section" v-if="currentFingerprint.meta && Object.keys(currentFingerprint.meta).length">
          <div class="rule-title"><el-tag size="small" type="info">Meta</el-tag> {{ $t('fingerprint.metaMatch') }}</div>
          <pre class="rule-content">{{ JSON.stringify(currentFingerprint.meta, null, 2) }}</pre>
        </div>

        <div class="rule-section" v-if="currentFingerprint.css && currentFingerprint.css.length">
          <div class="rule-title"><el-tag size="small">CSS</el-tag> {{ $t('fingerprint.cssMatch') }}</div>
          <pre class="rule-content">{{ currentFingerprint.css.join('\n') }}</pre>
        </div>

        <div class="rule-section" v-if="currentFingerprint.url && currentFingerprint.url.length">
          <div class="rule-title"><el-tag size="small">URL</el-tag> {{ $t('fingerprint.urlMatch') }}</div>
          <pre class="rule-content">{{ currentFingerprint.url.join('\n') }}</pre>
        </div>

        <div class="rule-section" v-if="currentFingerprint.dom">
          <div class="rule-title"><el-tag size="small" type="danger">DOM</el-tag> {{ $t('fingerprint.domMatch') }}</div>
          <pre class="rule-content">{{ formatDom(currentFingerprint.dom) }}</pre>
        </div>
      </div>

      <template #footer>
        <el-button @click="detailDialogVisible = false">{{ $t('common.close') }}</el-button>
      </template>
    </AppDrawer>

    <AppDrawer v-model="formDialogVisible"
      :title="fingerprintForm.id ? $t('fingerprint.editFingerprint') : $t('fingerprint.addFingerprintTitle')"
      size="800px">
      <el-form ref="fingerprintFormRef" :model="fingerprintForm" :rules="fingerprintRules" :label-position="locale === 'en-US' ? 'top' : 'right'" label-width="100px">
        <el-row :gutter="20">
          <el-col :xs="24" :sm="12">
            <el-form-item :label="$t('fingerprint.appName')" prop="name">
              <el-input v-model="fingerprintForm.name" placeholder="WordPress" />
            </el-form-item>
          </el-col>
          <el-col :xs="24" :sm="12">
            <el-form-item :label="$t('fingerprint.category')" prop="category">
              <el-select v-model="fingerprintForm.category" :placeholder="$t('common.pleaseSelect')" filterable
                allow-create style="width: 100%">
                <el-option v-for="cat in categories" :key="cat" :label="cat" :value="cat" />
              </el-select>
            </el-form-item>
          </el-col>
        </el-row>
        <el-row :gutter="20">
          <el-col :xs="24" :sm="12">
            <el-form-item :label="$t('fingerprint.fingerprintType')">
              <el-radio-group v-model="fingerprintForm.type">
                <el-radio label="passive">{{ $t('fingerprint.passive') }}</el-radio>
                <el-radio label="active">{{ $t('fingerprint.active') }}</el-radio>
              </el-radio-group>
            </el-form-item>
          </el-col>
          <el-col :xs="24" :sm="12">
            <el-form-item :label="$t('common.enable')">
              <el-switch v-model="fingerprintForm.enabled" />
            </el-form-item>
          </el-col>
        </el-row>
        <el-row :gutter="20">
          <el-col :xs="24" :sm="12">
            <el-form-item :label="$t('fingerprint.website')">
              <el-input v-model="fingerprintForm.website" placeholder="https://example.com" />
            </el-form-item>
          </el-col>
        </el-row>
        <el-form-item :label="$t('fingerprint.description')">
          <el-input v-model="fingerprintForm.description" type="textarea" :rows="2"
            :placeholder="$t('fingerprint.description')" />
        </el-form-item>

        <!-- 主动指纹路径配置 -->
        <el-form-item v-if="fingerprintForm.type === 'active'" :label="$t('fingerprint.activePaths')"
          prop="activePaths">
          <el-input v-model="fingerprintForm.activePathsText" type="textarea" :rows="3"
            :placeholder="$t('fingerprint.activePathsPlaceholder')"
            style="font-family: 'Consolas', 'Monaco', monospace" />
          <div class="form-tip">
            {{ $t('fingerprint.activeTip') }}
          </div>
        </el-form-item>

        <el-divider content-position="left">{{ $t('fingerprint.matchRules') }}</el-divider>

        <!-- ARL简化规则 -->
        <el-form-item :label="$t('fingerprint.customRule')" prop="rule">
          <el-input v-model="fingerprintForm.rule" type="textarea" :rows="4"
            :placeholder="$t('fingerprint.simplifiedRulePlaceholder')"
            style="font-family: 'Consolas', 'Monaco', monospace" />
          <div class="form-tip">
            <p style="margin: 5px 0 3px 0; font-weight: bold;">{{ $t('fingerprint.syntaxHelp') }}：</p>
            <ul style="margin: 0; padding-left: 20px; line-height: 1.8;">
              <li><code>body="keyword"</code> - {{ $t('fingerprint.bodyMatch') }}</li>
              <li><code>title="keyword"</code> - {{ $t('fingerprint.titleMatch') }}</li>
              <li><code>header="keyword"</code> - {{ $t('fingerprint.headerMatch') }}</li>
              <li><code>server="keyword"</code> - {{ $t('fingerprint.serverMatch') }}</li>
              <li><code>cookie="keyword"</code> - {{ $t('fingerprint.cookieMatch') }}</li>
              <li><code>icon_hash="number"</code> - Icon Hash</li>
            </ul>
            <p style="margin: 8px 0 3px 0; font-weight: bold;">{{ $t('fingerprint.matchLogic') }}：</p>
            <ul style="margin: 0; padding-left: 20px; line-height: 1.8;">
              <li><code>&&</code> - {{ $t('fingerprint.andLogic') }}</li>
              <li><code>||</code> - {{ $t('fingerprint.orLogic') }}</li>
            </ul>
          </div>
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="formDialogVisible = false">{{ $t('common.cancel') }}</el-button>
        <el-button type="primary" @click="handleSaveFingerprint">{{ $t('common.save') }}</el-button>
      </template>
    </AppDrawer>

    <AppDrawer v-model="importDialogVisible" :title="$t('fingerprint.importCustomFingerprint')" size="700px"
      :locked="importLoading">
      <el-alert type="info" :closable="false" style="margin-bottom: 15px">
        <template #title>{{ $t('fingerprint.supportMultiFormat') }}</template>
        <template #default>
          <div style="font-size: 12px">
            <p style="margin: 5px 0;"><strong>Format 1 - ARL
                finger.json：</strong><code>{"fingerprint": [{"cms": "xxx", "keyword": ["xxx"], "location": "body"}]}</code>
            </p>
            <p style="margin: 5px 0;"><strong>Format 2 - ARL finger.yml：</strong><code>- name: Weblogic</code> /
              <code>rule: body="xxx" && title="xxx"</code>
            </p>
            <p style="margin: 5px 0;"><strong>Format 3 - Simplified YAML：</strong><code>AppName:</code> +
              <code>- 'body="xxx" || title="xxx"'</code>
            </p>
          </div>
        </template>
      </el-alert>

      <el-upload ref="uploadRef" drag :auto-upload="false" :limit="500" accept=".json,.yml,.yaml"
        :on-change="handleFileChange" :disabled="importLoading" multiple :show-file-list="false">
        <el-icon class="el-icon--upload">
          <Upload />
        </el-icon>
        <div class="el-upload__text">{{ $t('fingerprint.uploadHint') }}</div>
        <template #tip>
          <div class="el-upload__tip">{{ $t('fingerprint.uploadTip') }}</div>
        </template>
      </el-upload>

      <div v-if="importFiles.length > 0" class="file-preview">
        <div class="preview-header">
          <span>{{ $t('fingerprint.selectedFile') }}: {{ importFiles.length }}</span>
          <el-button type="danger" link size="small" :disabled="importLoading" @click="clearImportFile">{{ $t('common.delete') }}</el-button>
        </div>
        <el-table :data="importFiles" max-height="200" size="small">
          <el-table-column prop="name" :label="$t('common.name')" show-overflow-tooltip />
          <el-table-column prop="size" label="Size" width="100">
            <template #default="{ row }">{{ formatFileSize(row.size) }}</template>
          </el-table-column>
          <el-table-column :label="$t('fingerprint.operation')" width="80">
            <template #default="{ $index }">
              <el-button type="danger" link size="small" :disabled="importLoading" @click="removeImportFile($index)">{{ $t('common.delete')
              }}</el-button>
            </template>
          </el-table-column>
        </el-table>
      </div>

      <InlineFeedback class="import-feedback" v-bind="importResults.custom" />
      <template #footer>
        <el-button :disabled="importLoading" @click="importDialogVisible = false">{{ $t('common.cancel') }}</el-button>
        <el-button type="primary" @click="handleImportFingerprints" :loading="importLoading"
          :disabled="importFiles.length === 0">
          {{ $t('fingerprint.import') }} ({{ importFiles.length }})
        </el-button>
      </template>
    </AppDrawer>

    <AppDrawer v-model="builtinImportDialogVisible" :title="$t('fingerprint.importBuiltinFingerprint')" size="600px"
      :locked="builtinImportLoading">
      <el-alert type="info" :closable="false" style="margin-bottom: 15px">
        <template #title>{{ $t('fingerprint.wappalyzerDataFormat') }}</template>
        <template #default>
          <div style="font-size: 12px">
            {{ $t('fingerprint.wappalyzerDataTip') }}<br />
            <a href="https://github.com/projectdiscovery/wappalyzergo/blob/main/fingerprints_data.json" target="_blank" rel="noopener noreferrer"
              class="link-primary">wappalyzergo GitHub</a>
          </div>
        </template>
      </el-alert>

      <el-upload ref="builtinUploadRef" drag :auto-upload="false" :limit="1" accept=".json"
        :on-change="handleBuiltinFileChange" :on-exceed="handleExceed" :disabled="builtinImportLoading">
        <el-icon class="el-icon--upload">
          <Upload />
        </el-icon>
        <div class="el-upload__text">{{ $t('fingerprint.uploadHint') }}</div>
        <template #tip>
          <div class="el-upload__tip">fingerprints_data.json</div>
        </template>
      </el-upload>

      <div v-if="builtinImportContent" class="file-preview">
        <div class="preview-header">
          <span>{{ $t('fingerprint.selectedFile') }} ({{ builtinImportFileName }})</span>
          <el-button type="danger" link size="small" :disabled="builtinImportLoading" @click="clearBuiltinImportFile">{{ $t('fingerprint.clear')
          }}</el-button>
        </div>
        <pre class="preview-content">{{ builtinImportContent.substring(0, 500) }}{{ builtinImportContent.length > 500 ?
          '\n...' : '' }}</pre>
      </div>

      <InlineFeedback class="import-feedback" v-bind="importResults.builtin" />
      <template #footer>
        <el-button :disabled="builtinImportLoading" @click="builtinImportDialogVisible = false">{{ $t('common.cancel') }}</el-button>
        <el-button type="primary" @click="handleImportBuiltinFingerprints" :loading="builtinImportLoading"
          :disabled="!builtinImportContent">{{ $t('fingerprint.import') }}</el-button>
      </template>
    </AppDrawer>

    <!-- 指纹验证对话框 -->
    <AppDrawer v-model="validateDialogVisible" :title="$t('fingerprint.validateFingerprint')" size="600px">
      <el-form label-width="80px">
        <el-form-item :label="$t('fingerprint.fingerprintName')">
          <el-input :value="validateFingerprint.name" disabled />
        </el-form-item>
        <el-form-item :label="$t('fingerprint.targetUrl')">
          <el-input v-model="validateUrl" :placeholder="$t('fingerprint.targetUrlPlaceholder')" />
        </el-form-item>
      </el-form>
      <div v-if="validateResult" class="validate-result" :class="{ 'matched': validateResult.matched }">
        <div class="result-header">
          <el-tag :type="validateResult.matched ? 'success' : 'info'" size="large">
            {{ validateResult.matched ? '✓ ' + $t('fingerprint.matched') : '✗ ' + $t('fingerprint.notMatched') }}
          </el-tag>
        </div>
        <pre class="result-details" v-html="DOMPurify.sanitize(formatValidateDetails(validateResult.details))"></pre>
      </div>
      <template #footer>
        <el-button @click="validateDialogVisible = false">{{ $t('common.close') }}</el-button>
        <el-button type="primary" @click="handleValidateFingerprint" :loading="validateLoading"
          :disabled="!validateUrl">{{ $t('fingerprint.validate') }}</el-button>
      </template>
    </AppDrawer>

    <!-- 批量验证对话框 -->
    <AppDrawer v-model="batchValidateDialogVisible" :title="$t('fingerprint.batchValidateFingerprint')" size="600px">
      <el-form :label-position="locale === 'en-US' ? 'top' : 'right'" label-width="100px">
        <el-form-item :label="$t('fingerprint.targetUrl')">
          <el-input v-model="batchValidateUrl" :placeholder="$t('fingerprint.targetUrlPlaceholder')" />
        </el-form-item>
        <el-form-item :label="$t('fingerprint.selectFingerprints')">
          <el-radio-group v-model="batchValidateScope">
            <el-radio label="all">{{ $t('fingerprint.allFingerprints') }}</el-radio>
            <el-radio label="builtin">{{ $t('fingerprint.builtinFingerprint') }}</el-radio>
            <el-radio label="custom">{{ $t('fingerprint.customFingerprint') }}</el-radio>
            <el-radio label="active">{{ $t('fingerprint.activeFingerprint') }}</el-radio>
          </el-radio-group>
        </el-form-item>
      </el-form>
      <el-alert type="info" :closable="false" show-icon style="margin-top: 10px;">
        <template #title>{{ $t('fingerprint.backgroundStatus') }}</template>
      </el-alert>
      <template #footer>
        <el-button @click="batchValidateDialogVisible = false">{{ $t('common.cancel') }}</el-button>
        <el-button type="primary" @click="handleBatchValidate" :loading="batchValidateLoading"
          :disabled="!batchValidateUrl">{{ $t('fingerprint.startValidate') }}</el-button>
      </template>
    </AppDrawer>

    <!-- 批量验证结果对话框 -->
    <AppDrawer v-model="batchResultDialogVisible" :title="$t('fingerprint.resultsTitle')" size="800px" read-only>
      <div v-if="batchValidateResult" class="batch-validate-result">
        <div v-if="persistentTask?.status === 'completed'" class="result-header" style="margin-bottom: 15px;">
          <el-tag type="success" size="large">
            {{ $t('fingerprint.matchedCount', { count: batchValidateResult.matchedCount }) }}
          </el-tag>
          <el-tag v-if="batchValidateResult.totalScanned" type="info" size="large" style="margin-left: 8px;">
            {{ $t('fingerprint.totalScanned', { count: batchValidateResult.totalScanned }) }}
          </el-tag>
        </div>
        <p v-else role="status">{{ batchStatusTitle }} · {{ t('fingerprint.batchCountUnconfirmed') }}</p>
        <div v-if="batchValidateResult.matched && batchValidateResult.matched.length > 0" class="matched-list">
          <el-table :data="batchValidateResult.matched" stripe max-height="400">
            <el-table-column prop="name" :label="$t('common.name')" width="200" />
            <el-table-column prop="source" :label="$t('fingerprint.type')" width="130">
              <template #default="{ row }">
                <el-tag size="small" :type="row.isBuiltin ? 'primary' : (row.isActive ? 'danger' : 'warning')">
                  {{ row.isBuiltin ? $t('poc.builtin') : (row.isActive ? $t('fingerprint.active') : $t('poc.custom')) }}
                </el-tag>
              </template>
            </el-table-column>
            <el-table-column prop="matchedConditions" :label="$t('fingerprint.matchRules')" min-width="300">
              <template #default="{ row }">
                <span style="color: #f56c6c;">{{ row.matchedConditions || '-' }}</span>
              </template>
            </el-table-column>
          </el-table>
        </div>
        <div v-else-if="persistentTask?.status === 'completed'">
          <el-empty :description="$t('fingerprint.noMatches')" :image-size="80" />
        </div>
      </div>
      <template #footer>
        <el-button @click="batchResultDialogVisible = false">{{ $t('common.close') }}</el-button>
      </template>
    </AppDrawer>

    <AppDrawer v-model="httpServiceMappingDialogVisible"
      :title="httpServiceMappingForm.id ? $t('fingerprint.editMapping') : $t('fingerprint.addMappingTitle')"
      size="500px">
      <el-form ref="httpServiceMappingFormRef" :model="httpServiceMappingForm" :rules="httpServiceMappingRules"
        label-width="100px">
        <el-form-item :label="$t('fingerprint.serviceName')" prop="serviceName">
          <el-input v-model="httpServiceMappingForm.serviceName"
            :placeholder="$t('fingerprint.serviceNamePlaceholder')" />
        </el-form-item>
        <el-form-item :label="$t('fingerprint.serviceType')" prop="isHttp">
          <el-radio-group v-model="httpServiceMappingForm.isHttp">
            <el-radio :label="true">{{ $t('fingerprint.httpService') }}</el-radio>
            <el-radio :label="false">{{ $t('fingerprint.nonHttpService') }}</el-radio>
          </el-radio-group>
        </el-form-item>
        <el-form-item :label="$t('fingerprint.description')">
          <el-input v-model="httpServiceMappingForm.description"
            :placeholder="$t('fingerprint.descriptionPlaceholder')" />
        </el-form-item>
        <el-form-item :label="$t('fingerprint.enabled')">
          <el-switch v-model="httpServiceMappingForm.enabled" />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="httpServiceMappingDialogVisible = false">{{ $t('common.cancel') }}</el-button>
        <el-button type="primary" @click="handleSaveHttpServiceMapping">{{ $t('common.save') }}</el-button>
      </template>
    </AppDrawer>

    <!-- 匹配现有资产对话框 -->
    <AppDrawer v-model="matchAssetsDialogVisible" :title="$t('fingerprint.matchExistingAssets')" size="900px">
      <el-descriptions :column="2" border size="small" style="margin-bottom: 15px">
        <el-descriptions-item :label="$t('fingerprint.fingerprintName')">{{ matchAssetsFingerprint.name
        }}</el-descriptions-item>
        <el-descriptions-item :label="$t('fingerprint.matchRules')">
          <el-tag v-if="matchAssetsFingerprint.rule" size="small" type="warning">{{ $t('fingerprint.customRule')
          }}</el-tag>
          <span v-else>-</span>
        </el-descriptions-item>
      </el-descriptions>

      <div v-if="!matchAssetsResult" class="match-assets-tip">
        <el-alert type="info" :closable="false" show-icon>
          <template #title>
            {{ $t('fingerprint.matchExistingAssets') }}
          </template>
          <template #default>
            <div class="hint-secondary" style="margin-top: 5px">
              {{ $t('fingerprint.matchFields') }}
            </div>
          </template>
        </el-alert>
        <div style="margin-top: 15px">
          <el-checkbox v-model="matchAssetsUpdateAsset">
            {{ $t('fingerprint.matchExistingAssets') }}
          </el-checkbox>
        </div>
      </div>

      <div v-if="matchAssetsResult" class="match-assets-result">
        <div class="result-header">
          <el-tag type="success" size="large">
            {{ $t('fingerprint.matchedAssets', { count: matchAssetsResult.matchedCount }) }}
          </el-tag>
          <span class="card-header-hint">
            {{ matchAssetsResult.duration }}
          </span>
        </div>
        <div v-if="matchAssetsResult.matchedList && matchAssetsResult.matchedList.length > 0" class="matched-list">
          <el-table :data="matchAssetsResult.matchedList" stripe max-height="400">
            <el-table-column prop="authority" :label="$t('fingerprint.assetAddress')" min-width="250"
              show-overflow-tooltip />
            <el-table-column prop="host" label="Host" width="150" />
            <el-table-column prop="port" label="Port" width="80" />
            <el-table-column prop="title" label="Title" min-width="200" show-overflow-tooltip />
            <el-table-column prop="service" label="Service" width="100" />
          </el-table>
        </div>
        <div v-else class="no-match">
          <el-empty :description="$t('fingerprint.noMatchedAssets')" :image-size="60" />
        </div>
      </div>

      <template #footer>
        <el-button @click="matchAssetsDialogVisible = false">{{ $t('common.close') }}</el-button>
        <el-button type="primary" @click="handleMatchAssets" :loading="matchAssetsLoading">
          {{ $t('fingerprint.startValidate') }}
        </el-button>
      </template>
    </AppDrawer>

    <!-- 主动指纹详情对话框 -->
    <AppDrawer v-model="activeFingerprintDetailDialogVisible"
      :title="currentActiveFingerprint.name || $t('fingerprint.activeFingerprintDetail')" size="800px" read-only>
      <el-descriptions :column="2" border size="small" style="margin-bottom: 15px">
        <el-descriptions-item :label="$t('fingerprint.appName')">{{ currentActiveFingerprint.name
        }}</el-descriptions-item>
        <el-descriptions-item :label="$t('fingerprint.status')">
          <el-tag :type="currentActiveFingerprint.enabled ? 'success' : 'info'" size="small">
            {{ currentActiveFingerprint.enabled ? $t('fingerprint.enabled') : $t('common.disabled') }}
          </el-tag>
        </el-descriptions-item>
        <el-descriptions-item :label="$t('fingerprint.description')" :span="2">{{ currentActiveFingerprint.description
          ||
          '-' }}</el-descriptions-item>
        <el-descriptions-item :label="$t('common.createTime')">{{ currentActiveFingerprint.createTime
        }}</el-descriptions-item>
        <el-descriptions-item :label="$t('common.updateTime')">{{ currentActiveFingerprint.updateTime
        }}</el-descriptions-item>
      </el-descriptions>

      <el-divider content-position="left">{{ $t('fingerprint.probePaths') }} ({{ (currentActiveFingerprint.paths ||
        []).length }})</el-divider>
      <div class="paths-list">
        <el-tag v-for="(path, idx) in (currentActiveFingerprint.paths || [])" :key="idx" size="small"
          style="margin-right: 8px; margin-bottom: 8px">
          {{ path }}
        </el-tag>
      </div>

      <el-divider content-position="left"
        v-if="currentActiveFingerprint.relatedFingerprints && currentActiveFingerprint.relatedFingerprints.length">
        {{ $t('fingerprint.relatedPassiveFingerprints') }} ({{ currentActiveFingerprint.relatedCount }})
      </el-divider>
      <el-table
        v-if="currentActiveFingerprint.relatedFingerprints && currentActiveFingerprint.relatedFingerprints.length"
        :data="currentActiveFingerprint.relatedFingerprints" stripe max-height="300" size="small">
        <el-table-column prop="name" :label="$t('common.name')" width="150" />
        <el-table-column prop="rule" :label="$t('fingerprint.matchRules')" min-width="300" show-overflow-tooltip />
        <el-table-column prop="source" :label="$t('fingerprint.type')" width="100">
          <template #default="{ row }">
            <el-tag size="small" :type="row.isBuiltin ? 'primary' : 'warning'">
              {{ row.isBuiltin ? $t('fingerprint.builtinFingerprint') : $t('fingerprint.customFingerprint') }}
            </el-tag>
          </template>
        </el-table-column>
        <el-table-column prop="enabled" :label="$t('fingerprint.status')" width="80">
          <template #default="{ row }">
            <el-tag size="small" :type="row.enabled ? 'success' : 'info'">
              {{ row.enabled ? $t('fingerprint.enabled') : $t('common.disabled') }}
            </el-tag>
          </template>
        </el-table-column>
      </el-table>
      <div
        v-else-if="!currentActiveFingerprint.relatedFingerprints || currentActiveFingerprint.relatedFingerprints.length === 0"
        class="no-related">
        <el-empty :description="$t('fingerprint.noRelatedPassive')" :image-size="60">
        </el-empty>
      </div>

      <template #footer>
        <el-button @click="activeFingerprintDetailDialogVisible = false">{{ $t('common.close') }}</el-button>
      </template>
    </AppDrawer>

    <!-- 主动指纹编辑对话框 -->
    <AppDrawer v-model="activeFingerprintFormDialogVisible"
      :title="activeFingerprintForm.id ? $t('fingerprint.editActiveFingerprint') : $t('fingerprint.addActiveFingerprint')"
      size="800px">
      <el-form ref="activeFingerprintFormRef" :model="activeFingerprintForm" :rules="activeFingerprintRules"
        label-width="100px">
        <el-form-item :label="$t('fingerprint.appName')" prop="name">
          <div style="display: flex; gap: 10px; width: 100%;">
            <el-input v-model="activeFingerprintForm.name" placeholder="WordPress, Nacos" style="flex: 1;" />
            <el-button type="primary" @click="handleSearchRelatedPassiveFingerprint" :loading="searchPassiveLoading">
              {{ $t('common.confirm') }}
            </el-button>
          </div>
        </el-form-item>
        <el-form-item :label="$t('fingerprint.probePaths')" prop="pathsText">
          <el-input v-model="activeFingerprintForm.pathsText" type="textarea" :rows="6"
            :placeholder="$t('fingerprint.pathsPlaceholder')" style="font-family: 'Consolas', 'Monaco', monospace" />
          <div class="form-tip">
            {{ $t('fingerprint.activeTip') }}
          </div>
        </el-form-item>
        <el-form-item :label="$t('fingerprint.description')">
          <el-input v-model="activeFingerprintForm.description" type="textarea" :rows="2"
            :placeholder="$t('fingerprint.descriptionPlaceholder')" />
        </el-form-item>
        <el-form-item :label="$t('fingerprint.enabled')">
          <el-switch v-model="activeFingerprintForm.enabled" />
        </el-form-item>

        <!-- 关联被动指纹区域 -->
        <el-divider content-position="left">{{ $t('fingerprint.relatedPassiveFingerprints') }}</el-divider>
        <div v-if="!activeFingerprintForm.name" class="passive-tip">
          <el-alert type="info" :closable="false" show-icon>
            {{ $t('fingerprint.appName') }}
          </el-alert>
        </div>
        <div v-else-if="searchPassiveLoading" style="text-align: center; padding: 20px;">
          <el-icon class="is-loading">
            <Loading />
          </el-icon>
          <span style="margin-left: 8px;">{{ $t('common.loading') }}</span>
        </div>
        <div v-else>
          <div v-if="relatedPassiveFingerprints.length > 0" class="related-passive-list">
            <el-table :data="relatedPassiveFingerprints" stripe max-height="200" size="small">
              <el-table-column prop="name" :label="$t('common.name')" width="150" />
              <el-table-column prop="rule" :label="$t('fingerprint.matchRules')" min-width="250"
                show-overflow-tooltip />
              <el-table-column prop="source" :label="$t('fingerprint.type')" width="80">
                <template #default="{ row }">
                  <el-tag size="small" :type="row.isBuiltin ? 'primary' : 'warning'">
                    {{ row.isBuiltin ? '内置' : '自定义' }}
                  </el-tag>
                </template>
              </el-table-column>
              <el-table-column label="操作" width="80">
                <template #default="{ row }">
                  <el-button v-if="!row.isBuiltin" type="primary" link size="small"
                    @click="handleEditRelatedPassive(row)">编辑</el-button>
                </template>
              </el-table-column>
            </el-table>
          </div>
          <div v-else-if="passiveSearched" class="no-passive">
            <el-empty :description="$t('fingerprint.noRelatedPassive')" :image-size="40" />
          </div>
          <div style="margin-top: 10px;">
            <el-button type="success" size="small" @click="handleAddRelatedPassive">
              <el-icon>
                <Plus />
              </el-icon>{{ $t('fingerprint.addPassiveFingerprint') }}
            </el-button>
          </div>
        </div>
      </el-form>
      <template #footer>
        <el-button @click="activeFingerprintFormDialogVisible = false">{{ $t('common.cancel') }}</el-button>
        <el-button type="primary" @click="handleSaveActiveFingerprint">{{ $t('common.save') }}</el-button>
      </template>
    </AppDrawer>

    <!-- 关联被动指纹编辑对话框 -->
    <AppDrawer v-model="relatedPassiveDialogVisible"
      :title="relatedPassiveForm.id ? $t('fingerprint.editPassiveFingerprint') : $t('fingerprint.addPassiveFingerprintTitle')"
      size="600px" append-to-body>
      <el-form ref="relatedPassiveFormRef" :model="relatedPassiveForm" :rules="relatedPassiveRules" label-width="100px">
        <el-form-item :label="$t('fingerprint.appName')">
          <el-input :value="relatedPassiveForm.name" disabled />
        </el-form-item>
        <el-form-item :label="$t('fingerprint.matchRules')" prop="rule">
          <el-input v-model="relatedPassiveForm.rule" type="textarea" :rows="4"
            :placeholder="$t('fingerprint.simplifiedRulePlaceholder')"
            style="font-family: 'Consolas', 'Monaco', monospace" />
          <div class="form-tip">
            {{ $t('fingerprint.syntaxHelp') }}
          </div>
        </el-form-item>
        <el-form-item :label="$t('fingerprint.enabled')">
          <el-switch v-model="relatedPassiveForm.enabled" />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="relatedPassiveDialogVisible = false">{{ $t('common.cancel') }}</el-button>
        <el-button type="primary" @click="handleSaveRelatedPassive">{{ $t('common.save') }}</el-button>
      </template>
    </AppDrawer>

    <!-- 主动指纹导入对话框 -->
    <AppDrawer v-model="activeImportDialogVisible" :title="$t('fingerprint.importActiveFingerprint')" size="700px" :locked="activeImportLoading">
      <el-alert type="info" :closable="false" style="margin-bottom: 15px">
        <template #default>
          <div style="font-size: 12px">
            <p style="margin: 5px 0;"><strong>{{ $t('fingerprint.activeYamlExample') }}：</strong></p>
            <pre style="background: #f5f5f5; padding: 8px; border-radius: 4px; margin: 5px 0;">Alibaba-Nacos:
  - "/nacos/"
SpringBoot-Actuator:
  - "/actuator"
  - "/prod-api/actuator"</pre>
          </div>
        </template>
      </el-alert>

      <el-upload ref="activeUploadRef" drag :auto-upload="false" :limit="1" accept=".yaml,.yml"
        :on-change="handleActiveFileChange" :show-file-list="false">
        <el-icon class="el-icon--upload">
          <Upload />
        </el-icon>
        <div class="el-upload__text">{{ $t('fingerprint.uploadHint') }}</div>
        <template #tip>
          <div class="el-upload__tip">.yaml / .yml</div>
        </template>
      </el-upload>

      <div v-if="activeImportContent" class="file-preview">
        <div class="preview-header">
          <span>{{ $t('fingerprint.selectedFile') }} ({{ activeImportFileName }})</span>
          <el-button type="danger" link size="small" @click="clearActiveImportFile">{{ $t('fingerprint.clear')
          }}</el-button>
        </div>
        <pre class="preview-content">{{ activeImportContent.substring(0, 800) }}{{ activeImportContent.length > 800 ?
          '\n...' : '' }}</pre>
      </div>

      <template #footer>
        <el-button :disabled="activeImportLoading" @click="activeImportDialogVisible = false">{{ $t('common.cancel') }}</el-button>
        <el-button type="primary" @click="handleImportActiveFingerprints" :loading="activeImportLoading"
          :disabled="!activeImportContent">{{ $t('fingerprint.import') }}</el-button>
      </template>
    </AppDrawer>

    <!-- HTTP服务映射导入对话框 -->
    <AppDrawer v-model="httpServiceImportDialogVisible" :title="$t('fingerprint.importHttpServiceConfig')"
      size="700px" :locked="httpServiceImportLoading">
      <el-alert type="warning" :closable="false" style="margin-bottom: 15px">
        <template #default>
          <div>{{ $t('fingerprint.httpServiceImportTip') }}</div>
        </template>
      </el-alert>

      <el-upload ref="httpServiceUploadRef" :auto-upload="false" :show-file-list="false" accept=".txt"
        :on-change="handleHttpServiceFileChange">
        <template #trigger>
          <span class="el-button el-button--primary"><span>{{ $t('fingerprint.selectFile') }}</span></span>
        </template>
        <span class="text-muted" style="margin-left: 10px">{{ httpServiceImportFileName ||
          $t('fingerprint.noFileSelected')
        }}</span>
      </el-upload>

      <el-input v-model="httpServiceImportContent" type="textarea" :rows="15"
        :placeholder="$t('fingerprint.httpServiceImportPlaceholder')" style="margin-top: 15px" />

      <template #footer>
        <el-button :disabled="httpServiceImportLoading" @click="httpServiceImportDialogVisible = false">{{ $t('common.cancel') }}</el-button>
        <el-button type="primary" @click="handleImportHttpService" :loading="httpServiceImportLoading"
          :disabled="!httpServiceImportContent">{{ $t('fingerprint.import') }}</el-button>
      </template>
    </AppDrawer>

    <!-- 主动指纹验证对话框 -->
    <AppDrawer v-model="activeValidateDialogVisible" :title="$t('fingerprint.validateActiveFingerprint')" size="800px">
      <el-form :label-position="locale === 'en-US' ? 'top' : 'right'" label-width="100px">
        <el-form-item :label="$t('fingerprint.fingerprintName')">
          <el-input :value="activeValidateFingerprint.name" disabled />
        </el-form-item>
        <el-form-item :label="$t('fingerprint.probePaths')">
          <div class="paths-preview">
            <el-tag v-for="(path, idx) in (activeValidateFingerprint.paths || []).slice(0, 5)" :key="idx" size="small"
              style="margin-right: 5px; margin-bottom: 3px">
              {{ path }}
            </el-tag>
            <el-tag v-if="activeValidateFingerprint.paths && activeValidateFingerprint.paths.length > 5" size="small"
              type="info">
              +{{ activeValidateFingerprint.paths.length - 5 }}
            </el-tag>
          </div>
        </el-form-item>
        <el-form-item :label="$t('fingerprint.targetUrl')">
          <el-input v-model="activeValidateUrl" :placeholder="$t('fingerprint.targetUrlPlaceholder')" />
        </el-form-item>
      </el-form>
      <div v-if="activeValidateResult" class="validate-result" :class="{ 'matched': activeValidateResult.matched }">
        <div class="result-header">
          <el-tag :type="activeValidateResult.matched ? 'success' : 'info'" size="large">
            {{ activeValidateResult.matched ? '✓ ' + $t('fingerprint.matched') : '✗ ' + $t('fingerprint.notMatched') }}
          </el-tag>
        </div>
        <el-table :data="activeValidateResult.results" stripe max-height="350" size="small" style="margin-top: 15px">
          <el-table-column prop="path" :label="$t('fingerprint.probePaths')" width="200" />
          <el-table-column prop="statusCode" label="Status" width="80">
            <template #default="{ row }">
              <el-tag v-if="row.statusCode"
                :type="row.statusCode >= 200 && row.statusCode < 400 ? 'success' : 'warning'" size="small">
                {{ row.statusCode }}
              </el-tag>
              <span v-else class="text-secondary">-</span>
            </template>
          </el-table-column>
          <el-table-column prop="matched" :label="$t('fingerprint.matched')" width="80">
            <template #default="{ row }">
              <el-tag :type="row.matched ? 'success' : 'info'" size="small">
                {{ row.matched ? $t('common.yes') : $t('common.no') }}
              </el-tag>
            </template>
          </el-table-column>
          <el-table-column prop="matchedDetails" :label="$t('fingerprint.detail')" min-width="300">
            <template #default="{ row }">
              <span v-if="row.matched" class="text-success hint-secondary">{{ row.matchedDetails }}</span>
              <span v-else class="hint-secondary">{{ row.matchedDetails }}</span>
            </template>
          </el-table-column>
        </el-table>
      </div>
      <template #footer>
        <el-button @click="activeValidateDialogVisible = false">{{ $t('common.close') }}</el-button>
        <el-button type="primary" @click="handleActiveValidateFingerprint" :loading="activeValidateLoading"
          :disabled="!activeValidateUrl">{{ $t('fingerprint.validate') }}</el-button>
      </template>
    </AppDrawer>
  </div>
</template>

<script setup>
import AppDrawer from '@/components/common/AppDrawer.vue'
import { useActionFeedback } from '@/composables/useActionFeedback'
import ActionMark from '@/components/common/ActionMark.vue'
import { useSaveStatus } from '@/composables/useSaveStatus'
import InlineFeedback from '@/components/common/InlineFeedback.vue'
import { useCopyFeedback } from '@/composables/useCopyFeedback'
import { sessionCache } from '@/utils/sessionPrivacy'
import { customFingerprintYaml } from '@/utils/customFingerprintExport'
import { fingerprintImportReceipt } from '@/utils/fingerprintImportReceipt'
import { vFitTable } from '@/directives/fitTable'
import ReadFailure from '@/components/common/ReadFailure.vue'
import { useTableRead, useReadState, readConfig, successfulResponse } from '@/composables/useReadState'
import { usePageRefresh } from '@/composables/usePageRefresh'
import { ref, reactive, onMounted, onUnmounted, computed, watch } from 'vue'
import DOMPurify from 'dompurify'
import { useRoute, useRouter } from 'vue-router'
import { ElMessageBox } from 'element-plus'
import { clearFeedback, feedback } from '@/utils/feedback'
import { Plus, Refresh, ArrowDown, Delete, Upload, Search, Download, Operation, Loading, Check, CircleCheck, CircleClose, VideoPause, Close } from '@element-plus/icons-vue'
import { useI18n } from 'vue-i18n'
import { getFingerprintList, saveFingerprint, deleteFingerprint, getFingerprintCategories, syncFingerprints, updateFingerprintEnabled, batchUpdateFingerprintEnabled, importFingerprints, clearCustomFingerprints, validateFingerprint as validateFingerprintApi, batchValidateFingerprints, getFingerprintBatchProgress, getFingerprintBatchResult, stopFingerprintBatchValidate, matchFingerprintAssets, getHttpServiceMappingList, saveHttpServiceMapping, deleteHttpServiceMapping, getHttpServiceConfig, saveHttpServiceConfig, exportHttpServiceConfig, importHttpServiceConfig, getActiveFingerprintList, saveActiveFingerprint, deleteActiveFingerprint, importActiveFingerprints, exportActiveFingerprints, clearActiveFingerprints, validateActiveFingerprint } from '@/api/fingerprint'
import { saveAs } from 'file-saver'

const clipboard = useCopyFeedback({ legacy: true })
const actions = useActionFeedback()
const { t, locale } = useI18n()
const route = useRoute()
const router = useRouter()

// 有效的tab名称
const validTabs = ['builtin', 'custom', 'activeFingerprint', 'httpServiceMapping']

// 从URL获取初始tab
const getInitialTab = () => {
  const tab = route.query.tab
  return validTabs.includes(tab) ? tab : 'builtin'
}

const activeTab = ref(getInitialTab())

// 监听路由变化，更新activeTab
watch(() => route.query.tab, (newTab) => {
  if (validTabs.includes(newTab) && newTab !== activeTab.value) {
    activeTab.value = newTab
  }
})

// 批量操作
const batchEnabledLoading = ref(false)

// 内置指纹
const builtinFingerprints = ref([])
const builtinFilter = reactive({
  category: '',
  keyword: ''
})
const builtinPagination = reactive({
  page: 1,
  pageSize: 50,
  total: 0
})

// 自定义指纹
const customFingerprints = ref([])
const customFilter = reactive({
  category: '',
  keyword: '',
  enabled: null
})
const customPagination = reactive({
  page: 1,
  pageSize: 20,
  total: 0
})

// 分类和统计
const categories = ref([])
const stats = ref({})
const syncLoading = ref(false)

// 导入对话框（自定义指纹）- 支持批量
const importDialogVisible = ref(false)
const importFiles = ref([]) // 批量文件列表
const importLoading = ref(false)
const uploadRef = ref()

// 导入对话框（内置指纹）
const builtinImportDialogVisible = ref(false)
const builtinImportContent = ref('')
const builtinImportFileName = ref('')
const builtinImportLoading = ref(false)
const builtinUploadRef = ref()
const importResults = reactive({ builtin: null, custom: null })
watch([importDialogVisible, () => importFiles.value.length], () => { importResults.custom = null }, { flush: 'sync' })
watch([builtinImportDialogVisible, builtinImportContent], () => { importResults.builtin = null }, { flush: 'sync' })

// 导出
const exportLoading = ref(false)

// 验证对话框
const validateDialogVisible = ref(false)
const validateFingerprint = ref({})
const validateUrl = ref('')
const validateResult = ref(null)
const validateLoading = ref(false)

// 批量验证对话框
const batchValidateDialogVisible = ref(false)
const batchResultDialogVisible = ref(false)
const batchValidateUrl = ref('')
const batchValidateScope = ref('all')
const batchValidateResult = ref(null)
const batchValidateLoading = ref(false)
// 批量验证异步进度
const batchTaskId = ref(null)
const batchProgress = reactive({ total: 0, completed: 0, matched: 0 })
const batchTaskStatus = ref('')
let batchPollTimer = null
const batchCache = sessionCache('fingerprint')

// 常驻任务状态（页面顶部进度条）
const persistentTask = ref(null)
const batchStatusTitle = computed(() => {
  switch (persistentTask.value?.status) {
    case 'running': return t('fingerprint.batchRunning')
    case 'completed': return t('fingerprint.batchComplete')
    case 'failed': return t('fingerprint.batchFailed')
    case 'stopping': return t('fingerprint.batchStopping')
    case 'stopped': return t('fingerprint.batchStopped')
    default: return t('fingerprint.batchUnconfirmed')
  }
})

// 匹配现有资产对话框
const matchAssetsDialogVisible = ref(false)
const matchAssetsFingerprint = ref({})
const matchAssetsResult = ref(null)
const matchAssetsLoading = ref(false)
const matchAssetsUpdateAsset = ref(true) // 默认勾选更新资产

// 详情对话框
const detailDialogVisible = ref(false)
const currentFingerprint = ref({})

// 编辑对话框
const formDialogVisible = ref(false)
const fingerprintFormRef = ref()
const fingerprintForm = reactive({
  id: '',
  name: '',
  category: '',
  website: '',
  description: '',
  rule: '',
  type: 'passive', // passive: 被动指纹, active: 主动指纹
  activePaths: [],
  activePathsText: '', // 用于编辑的文本形式
  source: 'custom',
  enabled: true
})
const fingerprintRules = {
  name: [{ required: true, message: '请输入应用名称', trigger: 'blur' }],
  rule: [{ required: true, message: '请输入匹配规则', trigger: 'blur' }]
}

// HTTP服务映射
const httpServiceSubTab = ref('serviceMapping') // 子tab: serviceMapping, webPorts
const httpServiceMappings = ref([])
const httpServiceAllData = ref([])
const httpServiceFilter = reactive({
  isHttp: null,
  keyword: ''
})
const httpServiceStats = ref({
  total: 0,
  httpCount: 0,
  nonHttpCount: 0
})
const httpServicePagination = reactive({
  page: 1,
  pageSize: 10,
  total: 0
})

// HTTP服务映射编辑对话框
const httpServiceMappingDialogVisible = ref(false)
const httpServiceMappingFormRef = ref()
const httpServiceMappingForm = reactive({
  id: '',
  serviceName: '',
  isHttp: true,
  description: '',
  enabled: true
})
const httpServiceMappingRules = {
  serviceName: [{ required: true, message: '请输入服务名称', trigger: 'blur' }]
}

// Web端口配置
const webPortsSaving = ref(false)
const webPortsConfig = reactive({
  httpPortsText: '',
  httpsPortsText: '',
  nonHttpPortsText: '',
  description: ''
})

const { status: portStatus, confirm: portsSaved, reset: resetPortStatus, error: portError } =
  useSaveStatus(webPortsConfig, webPortsSaving)

// HTTP服务映射导入导出
const httpServiceImportDialogVisible = ref(false)
const httpServiceImportContent = ref('')
const httpServiceImportFileName = ref('')
const httpServiceImportLoading = ref(false)
let httpImportRevision = 0
watch([httpServiceImportDialogVisible, httpServiceImportContent, activeTab], () => {
  httpImportRevision++
}, { flush: 'sync' })
const httpServiceUploadRef = ref()

// 默认端口配置
const defaultHttpPorts = [80, 8080, 8000, 8888, 8081, 8082, 8083, 8084, 8085, 8086, 8087, 8088, 8089, 8090, 9000, 9001, 9080, 3000, 3001, 5000, 5001, 8008, 8009, 8181, 8200, 8300, 8400, 8500, 8600, 8800, 8880, 8983, 9090, 9091, 9200, 9300, 10000]
const defaultHttpsPorts = [443, 8443, 9443, 4443, 10443]
const defaultNonHttpPorts = [
  // 远程管理
  22, 23, 3389, 5900, 5901, 5902,
  // 文件传输
  20, 21, 69,
  // 邮件服务
  25, 110, 143, 465, 587, 993, 995,
  // 数据库
  1433, 1521, 3306, 5432, 6379, 27017, 9042,
  // 消息队列
  5672, 6650, 9092,
  // 目录服务
  389, 636,
  // DNS
  53,
  // Windows服务
  135, 137, 138, 139, 445,
  // 其他
  111, 161, 162, 514, 1080, 1194, 1883, 2049, 2181, 3268, 3269, 11211
]

// 主动扫描指纹
const activeFingerprints = ref([])
const activeFingerprintFilter = reactive({
  keyword: '',
  enabled: null
})
const activeFingerprintPagination = reactive({
  page: 1,
  pageSize: 20,
  total: 0
})
const activeFingerprintStats = ref({
  total: 0,
  enabled: 0
})

// 主动指纹详情对话框
const activeFingerprintDetailDialogVisible = ref(false)
const currentActiveFingerprint = ref({})

// 主动指纹编辑对话框
const activeFingerprintFormDialogVisible = ref(false)
const activeFingerprintFormRef = ref()
const activeFingerprintForm = reactive({
  id: '',
  name: '',
  paths: [],
  pathsText: '',
  description: '',
  enabled: true
})
const activeFingerprintRules = {
  name: [{ required: true, message: '请输入应用名称', trigger: 'blur' }],
  pathsText: [{ required: true, message: '请输入探测路径', trigger: 'blur' }]
}

// 主动指纹导入对话框
const activeImportDialogVisible = ref(false)
const activeImportContent = ref('')
const activeImportFileName = ref('')
const activeImportLoading = ref(false)
const activeUploadRef = ref()
const activeExportLoading = ref(false)

// 主动指纹验证对话框
const activeValidateDialogVisible = ref(false)
const activeValidateFingerprint = ref({})
const activeValidateUrl = ref('')
const activeValidateResult = ref(null)
const activeValidateLoading = ref(false)

// 关联被动指纹
const searchPassiveLoading = ref(false)
const passiveSearched = ref(false)
const relatedPassiveFingerprints = ref([])
const relatedPassiveDialogVisible = ref(false)
const relatedPassiveFormRef = ref()
const relatedPassiveForm = reactive({
  id: '',
  name: '',
  rule: '',
  enabled: true
})
const relatedPassiveRules = {
  rule: [{ required: true, message: '请输入匹配规则', trigger: 'blur' }]
}

const { loading: builtinLoading, failed: builtinFailed, load: builtinRead } = useTableRead(builtinFingerprints, builtinPagination)
const { loading: customLoading, ready: customReady, failed: customFailed, load: customRead } = useTableRead(customFingerprints, customPagination)
let appliedCustomQuery
const { loading: activeFingerprintLoading, failed: activeFingerprintFailed, load: activeFingerprintRead } = useTableRead(activeFingerprints, activeFingerprintPagination)
const { loading: httpServiceLoading, failed: httpServiceFailed, load: httpServiceRead } = useTableRead(httpServiceAllData)
const { loading: webPortsLoading, failed: webPortsFailed, ready: webPortsReady, run: webPortsRead } = useReadState()

onMounted(() => {
  // 如果URL没有tab参数，添加默认的tab参数
  if (!route.query.tab) {
    router.replace({ query: { ...route.query, tab: activeTab.value } })
  }
  loadCategories()
  // 恢复持久化的批量验证任务
  restorePersistentTask()
  // 根据当前tab加载数据
  handleTabChange(activeTab.value)
})

onUnmounted(() => {
  httpImportRevision++
  importFiles.value = []
  if (batchPollTimer) {
    clearInterval(batchPollTimer)
    batchPollTimer = null
  }
})

function handleTabChange(tab) {
  // Tab切换时更新URL
  router.replace({ query: { ...route.query, tab: tab } })
  loadTab(tab)
}

usePageRefresh(() => Promise.all([loadCategories(), loadTab(activeTab.value, true)]))

function loadTab(tab, force = false) {
  if (tab === 'builtin' && (force || !builtinFingerprints.value.length)) {
    return loadBuiltinFingerprints()
  } else if (tab === 'custom' && (force || !customFingerprints.value.length)) {
    return loadCustomFingerprints()
  } else if (tab === 'activeFingerprint' && (force || !activeFingerprints.value.length)) {
    return loadActiveFingerprints()
  } else if (tab === 'httpServiceMapping' && (force || !httpServiceMappings.value.length)) {
    return loadHttpServiceMappings()
  }
}

async function loadCategories() {
  try {
    const res = await getFingerprintCategories()
    if (res.code === 0) {
      categories.value = res.categories || []
      stats.value = res.stats || {}
    }
  } catch (e) {
    console.error('Failed to load categories:', e)
  }
}

function loadBuiltinFingerprints() {
  return builtinRead(() => getFingerprintList({
    category: builtinFilter.category,
    keyword: builtinFilter.keyword,
    isBuiltin: true,
    page: builtinPagination.page,
    pageSize: builtinPagination.pageSize
  }))
}

function loadCustomFingerprints() {
  const params = {
    isBuiltin: false,
    category: customFilter.category,
    keyword: customFilter.keyword,
    page: customPagination.page,
    pageSize: customPagination.pageSize
  }
  // 添加状态筛选
  if (customFilter.enabled !== null && customFilter.enabled !== '') {
    params.enabled = customFilter.enabled
  }

  return customRead(() => getFingerprintList(params), () => {
    appliedCustomQuery = params
  })
}

function resetCustomFilter() {
  customFilter.category = ''
  customFilter.keyword = ''
  customFilter.enabled = null
  customPagination.page = 1
  loadCustomFingerprints()
}

// 批量更新启用状态
async function handleBatchEnabledCommand(command) {
  const enabled = command === 'enableAll'
  const action = t(enabled ? 'common.enable' : 'common.disable')

  try {
    await ElMessageBox.confirm(
      t('fingerprint.confirmUpdateAll', { action }),
      t('fingerprint.batchOperation'),
      { type: 'warning' }
    )
  } catch {
    return
  }

  batchEnabledLoading.value = true
  try {
    const res = await batchUpdateFingerprintEnabled({
      ids: [],  // 空数组，使用 all 参数
      all: true,
      enabled: enabled
    })
    if (res.code === 0) {
      feedback.success(res.msg || t('common.operationSuccess'))
      loadCustomFingerprints()
      loadCategories()
    } else {
      feedback.error(res.msg || t('common.operationFailed'))
    }
  } catch (err) {
    feedback.error(t('common.operationFailed'))
  } finally {
    batchEnabledLoading.value = false
  }
}

// 显示导入对话框
function showImportDialog() {
  importFiles.value = []
  if (uploadRef.value) {
    uploadRef.value.clearFiles()
  }
  importDialogVisible.value = true
}

// 处理文件选择（批量）
async function handleFileChange(file) {
  if (!file || !file.raw) return

  // 检查文件类型
  const fileName = file.name.toLowerCase()
  if (!fileName.endsWith('.json') && !fileName.endsWith('.yml') && !fileName.endsWith('.yaml')) {
    feedback.warning(t('feedback.unsupportedFile', { name: file.name }))
    return
  }

  // 检查是否已存在
  if (importFiles.value.some(f => f.name === file.name)) {
    return
  }

  // readAsText 会把无效字节替换成 U+FFFD，用户确认之前就已丢失原文。
  const selection = importFiles.value
  const current = () => importDialogVisible.value && selection === importFiles.value && !importLoading.value
  let bytes
  try {
    bytes = await file.raw.arrayBuffer()
  } catch {
    if (current()) feedback.error(t('common.operationFailed'))
    return
  }
  if (!current() || selection.some(entry => entry.name === file.name)) return
  let content
  try {
    content = new TextDecoder('utf-8', { fatal: true }).decode(bytes)
  } catch {
    feedback.error(t('fingerprint.fileEncodingError'))
    return
  }
  if (content.includes('\0')) {
    feedback.error(t('fingerprint.fileEncodingError'))
    return
  }
  selection.push({ name: file.name, size: file.size, content })
}

// 移除单个导入文件
function removeImportFile(index) {
  importFiles.value.splice(index, 1)
}

// 清除所有导入文件
function clearImportFile() {
  importFiles.value = []
  if (uploadRef.value) {
    uploadRef.value.clearFiles()
  }
}

// 格式化文件大小
function formatFileSize(bytes) {
  if (bytes < 1024) return bytes + ' B'
  if (bytes < 1024 * 1024) return (bytes / 1024).toFixed(1) + ' KB'
  return (bytes / (1024 * 1024)).toFixed(1) + ' MB'
}

// 导入指纹（批量）
function handleImportFingerprints() {
  const files = importFiles.value.map(({ content }) => ({ content, format: 'auto' }))
  return submitFingerprintFiles(files, importLoading, importDialogVisible, loadCustomFingerprints)
}

async function submitFingerprintFiles(files, loading, visible, reload) {
  if (loading.value) return
  if (!files.length) {
    feedback.warning(t('fingerprint.selectFile'))
    return
  }

  loading.value = true
  const replies = []
  const kind = files[0].isBuiltin ? 'builtin' : 'custom'
  importResults[kind] = null

  try {
    // 逐个文件导入
    for (const file of files) {
      try {
        replies.push(await importFingerprints(file))
      } catch {
        replies.push(null)
      }
    }

    const receipt = fingerprintImportReceipt(replies)
    const message = [
      t('fingerprint.' + receipt.key, receipt),
      ...receipt.issues.map(index => t('fingerprint.fileCheck', { index }))
    ].join('\n')
    if (receipt.issues.length) {
      importResults[kind] = { message, type: receipt.imported ? 'warning' : 'error' }
    } else {
      visible.value = false
      if (receipt.imported) feedback.success(message)
      else feedback.info(message)
    }
    reload()
    loadCategories()
  } catch {
    feedback.error(t('fingerprint.importFailed'))
  } finally {
    loading.value = false
  }
}

// 显示内置指纹导入对话框
function showBuiltinImportDialog() {
  builtinImportContent.value = ''
  builtinImportFileName.value = ''
  if (builtinUploadRef.value) {
    builtinUploadRef.value.clearFiles()
  }
  builtinImportDialogVisible.value = true
}

// 处理文件超出限制
function handleExceed() {
  feedback.warning(t('fingerprint.fileLimitExceeded'))
}

// 处理内置指纹文件选择
function handleBuiltinFileChange(file) {
  if (!file || !file.raw) return

  const reader = new FileReader()
  reader.onload = (e) => {
    let content = e.target.result
    // 去除BOM头
    if (content.charCodeAt(0) === 0xFEFF) {
      content = content.slice(1)
    }
    builtinImportContent.value = content
    builtinImportFileName.value = file.name
  }
  reader.onerror = () => {
    feedback.error(t('common.operationFailed'))
  }
  reader.readAsText(file.raw, 'UTF-8')
}

// 清除内置指纹导入文件
function clearBuiltinImportFile() {
  builtinImportContent.value = ''
  builtinImportFileName.value = ''
  if (builtinUploadRef.value) {
    builtinUploadRef.value.clearFiles()
  }
}

// 导入内置指纹（Wappalyzer格式）
function handleImportBuiltinFingerprints() {
  const content = builtinImportContent.value
  const files = content.trim() ? [{ content, format: 'wappalyzer', isBuiltin: true }] : []
  return submitFingerprintFiles(files, builtinImportLoading, builtinImportDialogVisible, loadBuiltinFingerprints)
}

// 截断规则显示
function truncateRule(rule) {
  if (!rule) return ''
  return rule.length > 50 ? rule.substring(0, 50) + '...' : rule
}

async function handleSyncCommand(command) {
  if (command === 'force') {
    try {
      await ElMessageBox.confirm('强制同步将删除所有内置指纹并重新导入，确定继续吗？', '提示', { type: 'warning' })
    } catch {
      return
    }
  }

  syncLoading.value = true
  try {
    const res = await syncFingerprints({ force: command === 'force' })
    if (successfulResponse(res)) {
      feedback.info(t('fingerprint.syncRequestReceived'))
      setTimeout(() => {
        loadCategories()
        loadBuiltinFingerprints()
      }, 3000)
    } else {
      feedback.error(t('common.operationFailed'))
    }
  } finally {
    syncLoading.value = false
  }
}

const updating = reactive(new Set())

function handleToggleEnabled(row) {
  return updateRowStatus(row, () => updateFingerprintEnabled({ id: row.id, enabled: row.enabled }))
}

async function updateRowStatus(row, save) {
  if (updating.has(row)) return
  const operation = 'fingerprint-status-' + row.id
  actions.reset(row)
  updating.add(row)
  try {
    const res = await save()
    if (successfulResponse(res)) {
      clearFeedback(operation)
      actions.done(row, t('common.statusUpdateSuccess'))
    } else {
      row.enabled = !row.enabled
      feedback.error(t('feedback.statusFailed'), operation)
    }
  } catch (error) {
    row.enabled = !row.enabled
    // Transport errors are already announced by the request interceptor.
    if (!error?.config && !error?.sessionExpiredHandled && error?.code !== 401) {
      feedback.error(t('feedback.statusFailed'), operation)
    }
  } finally {
    updating.delete(row)
  }
}

function showFingerprintDetail(row) {
  currentFingerprint.value = row
  detailDialogVisible.value = true
}

function showFingerprintForm(row = null) {
  if (row) {
    Object.assign(fingerprintForm, {
      id: row.id,
      name: row.name,
      category: row.category || '',
      website: row.website || '',
      description: row.description || '',
      rule: row.rule || '',
      type: row.type || 'passive',
      activePaths: row.activePaths || [],
      activePathsText: (row.activePaths || []).join('\n'),
      source: row.source || 'custom',
      enabled: row.enabled
    })
  } else {
    Object.assign(fingerprintForm, {
      id: '',
      name: '',
      category: '',
      website: '',
      description: '',
      rule: '',
      type: 'passive',
      activePaths: [],
      activePathsText: '',
      source: 'custom',
      enabled: true
    })
  }
  formDialogVisible.value = true
}

async function handleSaveFingerprint() {
  await fingerprintFormRef.value.validate()
  // 处理主动指纹路径
  if (fingerprintForm.type === 'active' && fingerprintForm.activePathsText) {
    fingerprintForm.activePaths = fingerprintForm.activePathsText
      .split('\n')
      .map(p => p.trim())
      .filter(p => p && p.startsWith('/'))
  } else {
    fingerprintForm.activePaths = []
  }
  const res = await saveFingerprint(fingerprintForm)
  if (res.code === 0) {
    feedback.success(t('fingerprint.saveSuccess'), 'fingerprint-save')
    formDialogVisible.value = false
    loadCustomFingerprints()
  } else {
    feedback.error(res.msg || t('common.operationFailed'), 'fingerprint-save')
  }
}

async function handleDeleteFingerprint(row) {
  await ElMessageBox.confirm(t('fingerprint.confirmDelete'), t('common.tip'), { type: 'warning' })
  let res
  try {
    res = await deleteFingerprint({ id: row.id })
  } catch (error) {
    // Axios failures with request config already have a localized interceptor notice.
    if (!error?.config && !error?.sessionExpiredHandled && error?.code !== 401) feedback.error(t('common.deleteUnconfirmed'))
    return
  }
  if (successfulResponse(res)) {
    feedback.success(t('fingerprint.deleteSuccess'))
    loadCustomFingerprints()
  } else {
    feedback.error(t(res?.code === 403 || res?.data?.code === 403 ? 'error.forbidden' : 'common.deleteFailed'))
  }
}

// 清空自定义指纹
async function handleClearCustomFingerprints() {
  try {
    await ElMessageBox.confirm(
      t('fingerprint.confirmClear'),
      t('common.warning'),
      {
        type: 'warning',
        confirmButtonText: t('poc.confirmClearBtn'),
        cancelButtonText: t('common.cancel'),
        confirmButtonClass: 'el-button--danger'
      }
    )

    const res = await clearCustomFingerprints({ clearAll: true })
    if (res.code === 0) {
      feedback.success(t('fingerprint.clearedCount', { count: res.deleted || 0 }))
      loadCustomFingerprints()
      loadCategories()
    } else {
      feedback.error(res.msg || t('fingerprint.clearFailed'))
    }
  } catch {
    // 用户取消
  }
}

// 导出自定义指纹（导出为单个yml文件）
async function handleExportFingerprints() {
  if (!customReady.value || exportLoading.value) return
  const query = appliedCustomQuery
  const total = customPagination.total
  if (!total) {
    feedback.warning(t('fingerprint.noDataToExport'))
    return
  }

  exportLoading.value = true

  try {
    const yamlContent = await customFingerprintYaml(query, total)
    if (!customReady.value || query !== appliedCustomQuery) throw new Error('List changed')

    // 创建Blob并下载
    const blob = new Blob([yamlContent], { type: 'text/yaml;charset=utf-8' })
    const dateStr = new Date().toISOString().slice(0, 10)
    saveAs(blob, `custom-fingerprints-${dateStr}.yml`)

    feedback.success(t('fingerprint.customExportSuccess', { count: total }))
  } catch {
    feedback.error(t('fingerprint.exportFailed'))
  } finally {
    exportLoading.value = false
  }
}

// 检查是否有任何匹配规则
function hasAnyRule(fp) {
  if (!fp) return false
  return (
    (fp.rule && fp.rule.length > 0) ||
    (fp.headers && Object.keys(fp.headers).length > 0) ||
    (fp.cookies && Object.keys(fp.cookies).length > 0) ||
    (fp.html && fp.html.length > 0) ||
    (fp.scripts && fp.scripts.length > 0) ||
    (fp.scriptSrc && fp.scriptSrc.length > 0) ||
    (fp.js && Object.keys(fp.js).length > 0) ||
    (fp.meta && Object.keys(fp.meta).length > 0) ||
    (fp.css && fp.css.length > 0) ||
    (fp.url && fp.url.length > 0) ||
    (fp.dom && fp.dom.length > 0)
  )
}

// 格式化DOM规则显示
function formatDom(dom) {
  if (!dom) return ''
  try {
    const parsed = JSON.parse(dom)
    return JSON.stringify(parsed, null, 2)
  } catch {
    return dom
  }
}

// 显示验证对话框
function showValidateDialog(row) {
  validateFingerprint.value = row
  validateUrl.value = ''
  validateResult.value = null
  validateDialogVisible.value = true
}

// 执行指纹验证
async function handleValidateFingerprint() {
  if (!validateUrl.value) {
    feedback.warning(t('fingerprint.pleaseEnterTargetUrl'))
    return
  }

  validateLoading.value = true
  validateResult.value = null

  try {
    const res = await validateFingerprintApi({
      id: validateFingerprint.value.id,
      url: validateUrl.value
    })

    if (res.code === 0) {
      validateResult.value = {
        matched: res.matched,
        details: res.details
      }
    } else {
      feedback.error(t('fingerprint.validateFailed'))
    }
  } catch (e) {
    feedback.error(t('feedback.validationRequest'))
  } finally {
    validateLoading.value = false
  }
}

// 格式化验证详情，高亮命中条件
function formatValidateDetails(details) {
  if (!details) return ''

  // 转义HTML特殊字符
  const escapeHtml = (str) => {
    return str
      .replace(/&/g, '&amp;')
      .replace(/</g, '&lt;')
      .replace(/>/g, '&gt;')
      .replace(/"/g, '&quot;')
      .replace(/'/g, '&#039;')
  }

  // 按行处理
  const lines = details.split('\n')
  const formattedLines = lines.map(line => {
    const escapedLine = escapeHtml(line)
    // 高亮包含 ✓ 的行（命中条件）
    if (line.includes('✓')) {
      return `<span class="matched-condition">${escapedLine}</span>`
    }
    return escapedLine
  })

  return formattedLines.join('\n')
}

// 显示批量验证对话框
function showBatchValidateDialog() {
  // 如果有正在运行的任务，提示用户
  if (persistentTask.value && persistentTask.value.status === 'running') {
    feedback.warning(t('feedback.batchRunning'))
    return
  }
  batchValidateUrl.value = ''
  batchValidateScope.value = 'all'
  batchValidateResult.value = null
  batchValidateDialogVisible.value = true
}

// 会话缓存只保存进度，不保存结果详情。
function saveBatchTaskToStorage() {
  if (!batchTaskId.value) return
  const data = {
    taskId: batchTaskId.value,
    url: batchValidateUrl.value,
    scope: batchValidateScope.value,
    status: batchTaskStatus.value,
    total: batchProgress.total,
    completed: batchProgress.completed,
    matched: batchProgress.matched,
    savedAt: Date.now()
  }
  batchCache.set(JSON.stringify(data))
}

// 恢复常驻任务（页面加载时调用）
function restorePersistentTask() {
  const saved = batchCache.get()
  if (!saved) return
  try {
    const info = JSON.parse(saved)
    if (info.taskId && Date.now() - info.savedAt < 2 * 60 * 60 * 1000) {
      batchTaskId.value = info.taskId
      batchValidateUrl.value = info.url || ''
      batchValidateScope.value = info.scope || 'all'
      batchTaskStatus.value = info.status || 'running'
      batchProgress.total = info.total || 0
      batchProgress.completed = info.completed || 0
      batchProgress.matched = info.matched || 0
      // 结果不在会话缓存中保存，点击查看结果时重新请求

      persistentTask.value = {
        taskId: info.taskId,
        url: info.url,
        scope: info.scope,
        status: info.status,
        total: info.total,
        completed: info.completed,
        matched: info.matched
      }

      if (info.status === 'running') {
        startBatchPolling()
      }
    } else {
      batchCache.remove()
    }
  } catch (e) {
    batchCache.remove()
  }
}

// 更新常驻任务状态
function updatePersistentTask(status) {
  if (!persistentTask.value) return
  persistentTask.value = {
    ...persistentTask.value,
    status,
    total: batchProgress.total,
    completed: batchProgress.completed,
    matched: batchProgress.matched
  }
}

// 关闭常驻任务
function dismissPersistentTask() {
  persistentTask.value = null
  batchCache.remove()
  if (batchPollTimer) {
    clearInterval(batchPollTimer)
    batchPollTimer = null
  }
  batchTaskId.value = null
  batchTaskStatus.value = ''
}

// 显示结果对话框
async function showBatchResultDialog() {
  batchResultDialogVisible.value = true
  // 如果还没有加载结果，主动请求
  if (!batchValidateResult.value && batchTaskId.value) {
    try {
      const res = await getFingerprintBatchResult({ taskId: batchTaskId.value })
      if (res.code === 0) {
        batchValidateResult.value = {
          matchedCount: res.matched || 0,
          totalScanned: res.total || 0,
          matched: res.results || []
        }
      }
    } catch (e) {
      console.error('Failed to load batch result:', e)
    }
  }
}

// 辅助函数：scope标签
function getScopeTagType(scope) {
  switch (scope) {
    case 'builtin': return 'primary'
    case 'custom': return 'warning'
    case 'active': return 'danger'
    default: return 'info'
  }
}
function getScopeLabel(scope) {
  switch (scope) {
    case 'builtin': return t('fingerprint.builtinFingerprint')
    case 'custom': return t('fingerprint.customFingerprint')
    case 'active': return t('fingerprint.activeFingerprint')
    default: return t('fingerprint.allFingerprints')
  }
}

// 执行批量验证（异步提交）
async function handleBatchValidate() {
  if (!batchValidateUrl.value) {
    feedback.warning(t('fingerprint.pleaseEnterTargetUrl'))
    return
  }

  batchValidateLoading.value = true
  batchValidateResult.value = null

  try {
    const res = await batchValidateFingerprints({
      url: batchValidateUrl.value,
      scope: batchValidateScope.value
    })

    if (res.code === 0 && res.taskId) {
      batchTaskId.value = res.taskId
      batchTaskStatus.value = 'running'
      batchProgress.total = 0
      batchProgress.completed = 0
      batchProgress.matched = 0

      // 初始化常驻任务
      persistentTask.value = {
        taskId: res.taskId,
        url: batchValidateUrl.value,
        scope: batchValidateScope.value,
        status: 'running',
        total: 0,
        completed: 0,
        matched: 0
      }

      saveBatchTaskToStorage()
      startBatchPolling()

      // 关闭弹窗
      batchValidateDialogVisible.value = false
      feedback.success(t('feedback.batchSent'))
    } else {
      feedback.error(t('fingerprint.validateFailed'))
    }
  } catch (e) {
    feedback.error(t('feedback.validationRequest'))
  } finally {
    batchValidateLoading.value = false
  }
}

// 轮询批量验证进度
function startBatchPolling() {
  if (batchPollTimer) clearInterval(batchPollTimer)
  batchPollTimer = setInterval(async () => {
    if (!batchTaskId.value) {
      clearInterval(batchPollTimer)
      batchPollTimer = null
      return
    }
    try {
      const res = await getFingerprintBatchProgress({ taskId: batchTaskId.value })
      if (res.code === 0) {
        batchProgress.total = res.total || 0
        batchProgress.completed = res.completed || 0
        batchProgress.matched = res.matched || 0
        batchTaskStatus.value = res.status

        if (res.status === 'running') {
          updatePersistentTask('running')
          saveBatchTaskToStorage()
        } else if (res.status === 'completed') {
          clearInterval(batchPollTimer)
          batchPollTimer = null
          // 结果不在这里加载，点击"查看结果"时再请求（减少轮询包大小）
          batchValidateResult.value = null
          batchTaskStatus.value = 'completed'
          updatePersistentTask('completed')
          persistentTask.value.matched = res.matched || 0
          saveBatchTaskToStorage()
          feedback.success(t('feedback.batchMatched', { count: res.matched || 0 }))
        } else if (res.status === 'failed') {
          clearInterval(batchPollTimer)
          batchPollTimer = null
          batchTaskStatus.value = 'failed'
          updatePersistentTask('failed')
          saveBatchTaskToStorage()
          feedback.error(t('fingerprint.batchFailed'))
        } else if (res.status === 'stopped') {
          clearInterval(batchPollTimer)
          batchPollTimer = null
          batchValidateResult.value = null
          batchTaskStatus.value = 'stopped'
          updatePersistentTask('stopped')
          persistentTask.value.matched = res.matched || 0
          saveBatchTaskToStorage()
          feedback.info(t('fingerprint.batchStopped'))
        }
      } else if (res.code === 404) {
        clearInterval(batchPollTimer)
        batchPollTimer = null
        batchTaskStatus.value = ''
        persistentTask.value = null
        batchCache.remove()
        feedback.error(t('feedback.taskExpired'))
      }
    } catch (e) {
      console.error('Poll batch progress error:', e)
    }
  }, 2000)
}

// 停止批量验证
async function handleStopBatchValidate() {
  if (!batchTaskId.value) return
  try {
    await stopFingerprintBatchValidate({ taskId: batchTaskId.value })
    batchTaskStatus.value = 'stopping'
    updatePersistentTask('stopping')
    feedback.info(t('feedback.stopRequested'))
  } catch (e) {
    feedback.error(t('feedback.stopFailed'))
  }
}

// 显示匹配现有资产对话框
function showMatchAssetsDialog(row) {
  matchAssetsFingerprint.value = row
  matchAssetsResult.value = null
  matchAssetsUpdateAsset.value = true // 重置为默认勾选
  matchAssetsDialogVisible.value = true
}

// 执行匹配现有资产
async function handleMatchAssets() {
  matchAssetsLoading.value = true
  matchAssetsResult.value = null

  try {
    const res = await matchFingerprintAssets({
      fingerprintId: matchAssetsFingerprint.value.id,
      updateAsset: matchAssetsUpdateAsset.value
    })

    if (res.code === 0) {
      matchAssetsResult.value = {
        matchedCount: res.matchedCount,
        totalScanned: res.totalScanned,
        updatedCount: res.updatedCount || 0,
        duration: res.duration,
        matchedList: res.matchedList || []
      }
      if (res.updatedCount > 0) {
        feedback.success(t('feedback.fingerprintsUpdated', { count: res.updatedCount }))
      }
    } else {
      feedback.error(t('feedback.matchFailed'))
    }
  } catch (e) {
    feedback.error(t('feedback.matchFailed'))
  } finally {
    matchAssetsLoading.value = false
  }
}

// ==================== HTTP服务映射相关方法 ====================

// 加载HTTP服务映射列表
function loadHttpServiceMappings() {
  // 构建请求参数，过滤掉 null 值
  const params = {}
  if (httpServiceFilter.isHttp !== null && httpServiceFilter.isHttp !== undefined && httpServiceFilter.isHttp !== '') {
    params.isHttp = httpServiceFilter.isHttp
  }
  if (httpServiceFilter.keyword) {
    params.keyword = httpServiceFilter.keyword
  }

  return httpServiceRead(() => getHttpServiceMappingList(params), () => {
    const list = httpServiceAllData.value
    const httpCount = list.filter(item => item.isHttp).length
    httpServiceStats.value = { total: list.length, httpCount, nonHttpCount: list.length - httpCount }
    httpServicePagination.total = list.length
    const start = (httpServicePagination.page - 1) * httpServicePagination.pageSize
    httpServiceMappings.value = list.slice(start, start + httpServicePagination.pageSize)
  })
}

// 显示HTTP服务映射编辑对话框
function showHttpServiceMappingForm(row = null) {
  if (row) {
    Object.assign(httpServiceMappingForm, {
      id: row.id,
      serviceName: row.serviceName,
      isHttp: row.isHttp,
      description: row.description || '',
      enabled: row.enabled
    })
  } else {
    Object.assign(httpServiceMappingForm, {
      id: '',
      serviceName: '',
      isHttp: true,
      description: '',
      enabled: true
    })
  }
  httpServiceMappingDialogVisible.value = true
}

// 保存HTTP服务映射
async function handleSaveHttpServiceMapping() {
  await httpServiceMappingFormRef.value.validate()
  const res = await saveHttpServiceMapping(httpServiceMappingForm)
  if (res.code === 0) {
    feedback.success(t('fingerprint.saveSuccess'), 'service-mapping-save')
    httpServiceMappingDialogVisible.value = false
    loadHttpServiceMappings()
  } else {
    feedback.error(t('feedback.failed'), 'service-mapping-save')
  }
}

// 切换HTTP服务映射启用状态
function handleToggleHttpServiceEnabled(row) {
  return updateRowStatus(row, () => saveHttpServiceMapping({
    id: row.id,
    serviceName: row.serviceName,
    isHttp: row.isHttp,
    description: row.description,
    enabled: row.enabled
  }))
}

// 删除HTTP服务映射
async function handleDeleteHttpServiceMapping(row) {
  await ElMessageBox.confirm(t('poc.confirmDeleteMapping'), t('common.tip'), { type: 'warning' })
  const res = await deleteHttpServiceMapping({ id: row.id })
  if (res.code === 0) {
    feedback.success(t('fingerprint.deleteSuccess'))
    loadHttpServiceMappings()
  } else {
    feedback.error(t('common.deleteFailed'))
  }
}

// ==================== Web端口配置相关方法 ====================

// 处理HTTP服务子tab切换
function handleHttpServiceSubTabChange(tab) {
  if (tab === 'serviceMapping' && httpServiceMappings.value.length === 0) {
    loadHttpServiceMappings()
  } else if (tab === 'webPorts' && !webPortsReady.value) {
    loadWebPortsConfig()
  }
}

// 加载Web端口配置
function loadWebPortsConfig() {
  return webPortsRead(getHttpServiceConfig, res => {
    const data = readConfig(res.data)
    for (const key of ['httpPorts', 'httpsPorts', 'nonHttpPorts']) {
      if (!Object.hasOwn(data, key) || (data[key] !== null && !Array.isArray(data[key]))) throw new TypeError('Invalid settings')
    }
    webPortsConfig.httpPortsText = (data.httpPorts || []).join(', ')
    webPortsConfig.httpsPortsText = (data.httpsPorts || []).join(', ')
    webPortsConfig.nonHttpPortsText = (data.nonHttpPorts || []).join(', ')
    webPortsConfig.description = data.description || ''
    resetPortStatus()
  })
}

// 解析端口文本为数组
function parsePortsText(text) {
  const ports = new Set()
  for (const token of text.split(/[,\s]+/)) {
    if (!token) continue
    if (!/^\d+$/.test(token)) return null
    const port = Number(token)
    if (port < 1 || port > 65535) return null
    ports.add(port)
  }
  return [...ports].sort((a, b) => a - b)
}

function parsePortsCount(text) {
  return parsePortsText(text)?.length ?? '—'
}

function warnInvalidPort() {
  feedback.warning(t('fingerprint.invalidPortEntry'))
}

// 保存Web端口配置
async function handleSaveWebPortsConfig() {
  if (!webPortsReady.value || webPortsSaving.value) return
  const httpPorts = parsePortsText(webPortsConfig.httpPortsText)
  const httpsPorts = parsePortsText(webPortsConfig.httpsPortsText)
  const nonHttpPorts = parsePortsText(webPortsConfig.nonHttpPortsText)

  if (!httpPorts || !httpsPorts || !nonHttpPorts) return warnInvalidPort()
  if (httpPorts.length === 0 && httpsPorts.length === 0) {
    feedback.warning(t('feedback.portRequired'))
    return
  }

  portError.value = ''
  webPortsSaving.value = true
  try {
    const res = await saveHttpServiceConfig({
      httpPorts,
      httpsPorts,
      nonHttpPorts,
      description: webPortsConfig.description
    })
    if (!webPortsReady.value) return
    if (successfulResponse(res)) {
      // 更新显示的文本（格式化后的）
      webPortsConfig.httpPortsText = httpPorts.join(', ')
      webPortsConfig.httpsPortsText = httpsPorts.join(', ')
      webPortsConfig.nonHttpPortsText = nonHttpPorts.join(', ')
      portsSaved()
    } else {
      portError.value = t('feedback.failed')
    }
  } catch (error) {
    if (webPortsReady.value && !error?.sessionExpiredHandled && error?.code !== 401) {
      portError.value = t('feedback.connectionFailed')
    }
  } finally {
    webPortsSaving.value = false
  }
}

// 恢复默认配置
function resetWebPortsToDefault() {
  webPortsConfig.httpPortsText = defaultHttpPorts.join(', ')
  webPortsConfig.httpsPortsText = defaultHttpsPorts.join(', ')
  webPortsConfig.nonHttpPortsText = defaultNonHttpPorts.join(', ')
  webPortsConfig.description = '默认端口配置'
}

// 添加常用HTTP端口
function addCommonHttpPorts() {
  const commonPorts = [80, 8080, 8000, 8888, 3000, 5000, 9000]
  const currentPorts = parsePortsText(webPortsConfig.httpPortsText)
  if (!currentPorts) return warnInvalidPort()
  const newPorts = [...new Set([...currentPorts, ...commonPorts])].sort((a, b) => a - b)
  webPortsConfig.httpPortsText = newPorts.join(', ')
}

// 添加常用HTTPS端口
function addCommonHttpsPorts() {
  const commonPorts = [443, 8443, 9443, 4443]
  const currentPorts = parsePortsText(webPortsConfig.httpsPortsText)
  if (!currentPorts) return warnInvalidPort()
  const newPorts = [...new Set([...currentPorts, ...commonPorts])].sort((a, b) => a - b)
  webPortsConfig.httpsPortsText = newPorts.join(', ')
}

// 添加常用非Web端口
function addCommonNonHttpPorts() {
  const commonPorts = [22, 23, 25, 110, 143, 135, 139, 445, 3306, 3389, 5432, 6379, 27017]
  const currentPorts = parsePortsText(webPortsConfig.nonHttpPortsText)
  if (!currentPorts) return warnInvalidPort()
  const newPorts = [...new Set([...currentPorts, ...commonPorts])].sort((a, b) => a - b)
  webPortsConfig.nonHttpPortsText = newPorts.join(', ')
}

// ==================== HTTP服务映射导入导出 ====================

// 显示HTTP服务映射导入对话框
function showHttpServiceImportDialog() {
  httpServiceImportContent.value = ''
  httpServiceImportFileName.value = ''
  if (httpServiceUploadRef.value) {
    httpServiceUploadRef.value.clearFiles()
  }
  httpServiceImportDialogVisible.value = true
}

// 处理HTTP服务映射文件选择
function handleHttpServiceFileChange(file) {
  httpServiceImportContent.value = ''
  httpServiceImportFileName.value = ''
  const revision = ++httpImportRevision
  const reader = new FileReader()
  reader.onload = (e) => {
    if (revision !== httpImportRevision || !batchCache.isCurrent() || !httpServiceImportDialogVisible.value) return
    httpServiceImportContent.value = e.target.result
    httpServiceImportFileName.value = file.name
  }
  reader.readAsText(file.raw)
}

// 导出HTTP服务映射配置
async function handleExportHttpService() {
  try {
    const res = await exportHttpServiceConfig()
    if (res.code === 0) {
      const blob = new Blob([res.content], { type: 'text/plain;charset=utf-8' })
      saveAs(blob, 'http-service-mapping.txt')
      feedback.success(t('fingerprint.exportSuccess'))
    } else {
      feedback.error(res.msg || t('fingerprint.exportFailed'))
    }
  } catch (e) {
    console.error('Export HTTP service config error:', e)
    feedback.error(t('fingerprint.exportFailed'))
  }
}

// 导入HTTP服务映射配置
async function handleImportHttpService() {
  if (httpServiceImportLoading.value || !httpServiceImportDialogVisible.value || !batchCache.isCurrent()) return
  const content = httpServiceImportContent.value
  if (!content.trim()) {
    feedback.warning(t('fingerprint.pleaseInputContent'))
    return
  }

  const revision = httpImportRevision
  const current = () => revision === httpImportRevision && batchCache.isCurrent()
  httpServiceImportLoading.value = true
  try {
    const decision = await ElMessageBox.confirm(t('fingerprint.httpServiceImportTip'), t('common.tip'), {
      type: 'warning', confirmButtonText: t('common.confirm'), cancelButtonText: t('common.cancel')
    }).catch(() => null)
    if (decision !== 'confirm' || !current()) return
    const res = await importHttpServiceConfig({ content })
    if (!current()) return

    if (successfulResponse(res)) {
      httpServiceImportDialogVisible.value = false
      feedback.success(t('fingerprint.importSuccess'))
      // 刷新数据
      loadHttpServiceMappings()
      loadWebPortsConfig()
    } else {
      feedback.error(t('fingerprint.importFailed'))
    }
  } catch {
    if (current()) feedback.error(t('fingerprint.importFailed'))
  } finally {
    httpServiceImportLoading.value = false
  }
}

// ==================== 主动扫描指纹相关方法 ====================

// 加载主动指纹列表
function loadActiveFingerprints() {
  const params = {
    page: activeFingerprintPagination.page,
    pageSize: activeFingerprintPagination.pageSize,
    keyword: activeFingerprintFilter.keyword
  }
  if (activeFingerprintFilter.enabled !== null && activeFingerprintFilter.enabled !== '') {
    params.enabled = activeFingerprintFilter.enabled
  }

  return activeFingerprintRead(() => getActiveFingerprintList(params), res => {
    activeFingerprintStats.value = res.stats || { total: 0, enabled: 0 }
  })
}

// 重置主动指纹筛选
function resetActiveFingerprintFilter() {
  activeFingerprintFilter.keyword = ''
  activeFingerprintFilter.enabled = null
  activeFingerprintPagination.page = 1
  loadActiveFingerprints()
}

// 显示主动指纹详情
function showActiveFingerprintDetail(row) {
  currentActiveFingerprint.value = row
  activeFingerprintDetailDialogVisible.value = true
}

// 显示主动指纹编辑对话框
function showActiveFingerprintForm(row = null) {
  // 重置关联被动指纹状态
  relatedPassiveFingerprints.value = []
  passiveSearched.value = false

  if (row) {
    Object.assign(activeFingerprintForm, {
      id: row.id,
      name: row.name,
      paths: row.paths || [],
      pathsText: (row.paths || []).join('\n'),
      description: row.description || '',
      enabled: row.enabled
    })
    // 编辑时自动搜索关联被动指纹
    if (row.name) {
      handleSearchRelatedPassiveFingerprint()
    }
  } else {
    Object.assign(activeFingerprintForm, {
      id: '',
      name: '',
      paths: [],
      pathsText: '',
      description: '',
      enabled: true
    })
  }
  activeFingerprintFormDialogVisible.value = true
}

// 搜索关联的被动指纹
async function handleSearchRelatedPassiveFingerprint() {
  if (!activeFingerprintForm.name) {
    feedback.warning(t('feedback.enterAppName'))
    return
  }

  searchPassiveLoading.value = true
  passiveSearched.value = false

  try {
    const res = await getFingerprintList({
      keyword: activeFingerprintForm.name,
      page: 1,
      pageSize: 100
    })

    if (res.code === 0) {
      // 精确匹配名称
      relatedPassiveFingerprints.value = (res.list || []).filter(fp => fp.name === activeFingerprintForm.name)
      passiveSearched.value = true
    }
  } catch (e) {
    feedback.error(t('feedback.searchFailed'))
  } finally {
    searchPassiveLoading.value = false
  }
}

// 新增关联被动指纹
function handleAddRelatedPassive() {
  if (!activeFingerprintForm.name) {
    feedback.warning(t('feedback.enterAppName'))
    return
  }

  Object.assign(relatedPassiveForm, {
    id: '',
    name: activeFingerprintForm.name,
    rule: '',
    enabled: true
  })
  relatedPassiveDialogVisible.value = true
}

// 编辑关联被动指纹
function handleEditRelatedPassive(row) {
  Object.assign(relatedPassiveForm, {
    id: row.id,
    name: row.name,
    rule: row.rule || '',
    enabled: row.enabled
  })
  relatedPassiveDialogVisible.value = true
}

// 保存关联被动指纹
async function handleSaveRelatedPassive() {
  await relatedPassiveFormRef.value.validate()

  const res = await saveFingerprint({
    id: relatedPassiveForm.id,
    name: relatedPassiveForm.name,
    rule: relatedPassiveForm.rule,
    source: 'custom',
    enabled: relatedPassiveForm.enabled
  })

  if (res.code === 0) {
    feedback.success(t('fingerprint.saveSuccess'), 'passive-fingerprint-save')
    relatedPassiveDialogVisible.value = false
    // 刷新关联被动指纹列表
    handleSearchRelatedPassiveFingerprint()
  } else {
    feedback.error(t('feedback.failed'), 'passive-fingerprint-save')
  }
}

// 保存主动指纹
async function handleSaveActiveFingerprint() {
  await activeFingerprintFormRef.value.validate()

  // 解析路径
  const paths = activeFingerprintForm.pathsText
    .split('\n')
    .map(p => p.trim())
    .filter(p => p && p.startsWith('/'))

  if (paths.length === 0) {
    feedback.warning(t('feedback.pathFormat'), 'active-fingerprint-save')
    return
  }

  const res = await saveActiveFingerprint({
    id: activeFingerprintForm.id,
    name: activeFingerprintForm.name,
    paths: paths,
    description: activeFingerprintForm.description,
    enabled: activeFingerprintForm.enabled
  })

  if (res.code === 0) {
    // 服务端可能返回"缺少同名被动指纹"等警告信息，需要透出
    if (res.msg && res.msg.indexOf('警告') !== -1) {
      feedback.warning(res.msg, 'active-fingerprint-save')
    } else {
      feedback.success(t('fingerprint.saveSuccess'), 'active-fingerprint-save')
    }
    activeFingerprintFormDialogVisible.value = false
    loadActiveFingerprints()
  } else {
    feedback.error(t('feedback.failed'), 'active-fingerprint-save')
  }
}

// 切换主动指纹启用状态
function handleToggleActiveFingerprintEnabled(row) {
  return updateRowStatus(row, () => saveActiveFingerprint({
    id: row.id,
    name: row.name,
    paths: row.paths,
    description: row.description,
    enabled: row.enabled
  }))
}

// 删除主动指纹
async function handleDeleteActiveFingerprint(row) {
  await ElMessageBox.confirm(t('fingerprint.confirmDeleteActive'), t('common.tip'), { type: 'warning' })
  const res = await deleteActiveFingerprint({ id: row.id })
  if (res.code === 0) {
    feedback.success(t('fingerprint.deleteSuccess'))
    loadActiveFingerprints()
  } else {
    feedback.error(t('common.deleteFailed'))
  }
}

// 清空主动指纹
async function handleClearActiveFingerprints() {
  try {
    await ElMessageBox.confirm(
      t('fingerprint.confirmClearActive'),
      t('common.warning'),
      {
        type: 'warning',
        confirmButtonText: t('poc.confirmClearBtn'),
        cancelButtonText: t('common.cancel'),
        confirmButtonClass: 'el-button--danger'
      }
    )

    const res = await clearActiveFingerprints()
    if (res.code === 0) {
      feedback.success(t('fingerprint.clearedCount', { count: res.deleted || 0 }))
      loadActiveFingerprints()
    } else {
      feedback.error(res.msg || t('fingerprint.clearFailed'))
    }
  } catch {
    // 用户取消
  }
}

// 显示主动指纹导入对话框
function showActiveImportDialog() {
  activeImportContent.value = ''
  activeImportFileName.value = ''
  if (activeUploadRef.value) {
    activeUploadRef.value.clearFiles()
  }
  activeImportDialogVisible.value = true
}

// 处理主动指纹文件选择
function handleActiveFileChange(file) {
  if (!file || !file.raw) return

  const reader = new FileReader()
  reader.onload = (e) => {
    let content = e.target.result
    // 去除BOM头
    if (content.charCodeAt(0) === 0xFEFF) {
      content = content.slice(1)
    }
    activeImportContent.value = content
    activeImportFileName.value = file.name
  }
  reader.onerror = () => {
    feedback.error(t('common.operationFailed'))
  }
  reader.readAsText(file.raw, 'UTF-8')
}

// 清除主动指纹导入文件
function clearActiveImportFile() {
  activeImportContent.value = ''
  activeImportFileName.value = ''
  if (activeUploadRef.value) {
    activeUploadRef.value.clearFiles()
  }
}

// 导入主动指纹
async function handleImportActiveFingerprints() {
  if (!activeImportContent.value.trim()) {
    feedback.warning(t('fingerprint.selectFile'))
    return
  }

  activeImportLoading.value = true
  try {
    const res = await importActiveFingerprints({
      content: activeImportContent.value
    })

    if (res.code === 0) {
      activeImportDialogVisible.value = false
      feedback.success(t('feedback.imported', { added: res.imported || 0, updated: res.updated || 0 }))
      loadActiveFingerprints()
    } else {
      feedback.error(res.msg || t('fingerprint.importFailed'))
    }
  } catch (err) {
    feedback.error(t('fingerprint.importFailed'))
  } finally {
    activeImportLoading.value = false
  }
}

// 导出主动指纹
async function handleExportActiveFingerprints() {
  if (activeFingerprintStats.value.total === 0) {
    feedback.warning(t('fingerprint.noDataToExport'))
    return
  }

  activeExportLoading.value = true
  try {
    const res = await exportActiveFingerprints()
    if (res.code === 0 && res.content) {
      const blob = new Blob([res.content], { type: 'text/yaml;charset=utf-8' })
      const dateStr = new Date().toISOString().slice(0, 10)
      saveAs(blob, `active-fingerprints-${dateStr}.yaml`)
      feedback.success(t('fingerprint.exportSuccess'))
    } else {
      feedback.error(t('fingerprint.exportFailed'))
    }
  } catch (err) {
    feedback.error(t('fingerprint.exportFailed'))
  } finally {
    activeExportLoading.value = false
  }
}

// 显示主动指纹验证对话框
function showActiveValidateDialog(row) {
  activeValidateFingerprint.value = row
  activeValidateUrl.value = ''
  activeValidateResult.value = null
  activeValidateDialogVisible.value = true
}

// 执行主动指纹验证
async function handleActiveValidateFingerprint() {
  if (!activeValidateUrl.value) {
    feedback.warning(t('fingerprint.pleaseEnterTargetUrl'))
    return
  }

  activeValidateLoading.value = true
  activeValidateResult.value = null

  try {
    const res = await validateActiveFingerprint({
      id: activeValidateFingerprint.value.id,
      url: activeValidateUrl.value
    })

    if (res.code === 0) {
      activeValidateResult.value = {
        matched: res.matched,
        results: res.results || []
      }
    } else {
      feedback.error(t('fingerprint.validateFailed'))
    }
  } catch (e) {
    feedback.error(t('feedback.validationRequest'))
  } finally {
    activeValidateLoading.value = false
  }
}
</script>

<style lang="scss" scoped>
@use "./settings/lists";

.fingerprint-name {
  display: block;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.fingerprint-page {
  @include lists.library;

  .rule-section {
    margin-bottom: 15px;

    .rule-title {
      font-weight: bold;
      margin-bottom: 8px;
      color: var(--el-text-color-regular);
      display: flex;
      align-items: center;
      gap: 8px;
    }

    .rule-content {
      background: var(--code-bg);
      color: var(--el-text-color-primary);
      padding: 12px;
      border-radius: 4px;
      font-family: 'Consolas', 'Monaco', 'Courier New', monospace;
      font-size: 13px;
      white-space: pre-wrap;
      word-break: break-all;
      max-height: 200px;
      overflow-y: auto;
      margin: 0;
      border: 1px solid var(--el-border-color);
    }
  }

  .match-logic-tip {
    margin-bottom: 15px;
  }

  .rules-container {
    max-height: 450px;
    overflow-y: auto;
    padding-right: 10px;
  }

  .no-rules {
    padding: 20px 0;
  }

  .rule-help {
    margin-top: 10px;
    padding: 10px;
    background: var(--el-fill-color-light);
    border-radius: 4px;
    font-size: 12px;
    color: var(--el-text-color-regular);

    p {
      margin: 0 0 5px 0;
      font-weight: bold;
    }

    ul {
      margin: 0;
      padding-left: 20px;
    }

    li {
      margin: 3px 0;
    }

    code {
      background: var(--el-fill-color);
      padding: 1px 4px;
      border-radius: 3px;
      font-family: 'Consolas', 'Monaco', monospace;
    }
  }

  .form-tip {
    font-size: 12px;
    color: var(--el-text-color-secondary);
    margin-top: 5px;
    line-height: 1.5;
  }

  .file-preview {
    margin-top: 15px;
    border: 1px solid var(--el-border-color);
    border-radius: 4px;
    overflow: hidden;

    .preview-header {
      display: flex;
      justify-content: space-between;
      align-items: center;
      padding: 8px 12px;
      background: var(--el-fill-color-light);
      border-bottom: 1px solid var(--el-border-color);
      font-size: 13px;
      color: var(--el-text-color-regular);
    }

    .preview-content {
      margin: 0;
      padding: 10px 12px;
      max-height: 200px;
      overflow-y: auto;
      font-family: 'Consolas', 'Monaco', monospace;
      font-size: 12px;
      background: var(--el-fill-color-light);
      color: var(--el-text-color-regular);
      white-space: pre-wrap;
      word-break: break-all;
    }
  }

  .fingerprint-id {
    border: none;
    background: transparent;
    padding: 0;
    text-align: left;
    font-family: 'Consolas', 'Monaco', monospace;
    font-size: 12px;
    color: var(--el-color-primary);
    cursor: pointer;

    &:hover {
      text-decoration: underline;
    }
  }

  .validate-result {
    margin-top: 15px;
    border: 1px solid var(--el-border-color);
    border-radius: 4px;
    overflow: hidden;

    &.matched {
      border-color: var(--el-color-success);
    }

    .result-header {
      padding: 10px 15px;
      background: var(--el-fill-color-light);
      border-bottom: 1px solid var(--el-border-color);
    }

    .result-details {
      margin: 0;
      padding: 12px 15px;
      font-family: 'Consolas', 'Monaco', monospace;
      font-size: 13px;
      background: var(--code-bg);
      color: var(--el-text-color-primary);
      white-space: pre-wrap;
      word-break: break-all;
      max-height: 300px;
      overflow-y: auto;

      :deep(.matched-condition) {
        color: var(--el-color-danger);
        font-weight: bold;
      }
    }
  }

  .batch-validate-result {
    margin-top: 15px;
    border: 1px solid var(--el-border-color);
    border-radius: 4px;
    overflow: hidden;

    .result-header {
      padding: 10px 15px;
      background: var(--el-fill-color-light);
      border-bottom: 1px solid var(--el-border-color);
    }

    .matched-list {
      padding: 10px;
    }

    .no-match {
      padding: 20px;
    }
  }

  .match-assets-tip {
    margin-bottom: 15px;
  }

  .match-assets-result {
    margin-top: 15px;
    border: 1px solid var(--el-border-color);
    border-radius: 4px;
    overflow: hidden;

    .result-header {
      padding: 10px 15px;
      background: var(--el-fill-color-light);
      border-bottom: 1px solid var(--el-border-color);
    }

    .matched-list {
      padding: 10px;
    }

    .no-match {
      padding: 20px;
    }
  }

  .paths-preview {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
  }

  .paths-list {
    padding: 10px;
    background: var(--el-fill-color-light);
    border-radius: 4px;
    max-height: 200px;
    overflow-y: auto;
  }

  .no-related {
    padding: 20px 0;
  }

  .passive-tip {
    margin-bottom: 15px;
  }

  .related-passive-list {
    margin-bottom: 10px;
  }

  .no-passive {
    padding: 10px 0;
  }
}
</style>
