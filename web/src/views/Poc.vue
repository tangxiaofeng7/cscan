<template>
  <div class="poc-page">
    <!-- 常驻全局批量验证任务进度条 -->
    <div v-if="persistentTask" class="persistent-task-bar">
      <el-card shadow="hover" class="persistent-task-card">
        <div class="persistent-task-content">
          <div class="persistent-task-info">
            <el-icon :size="18" :class="persistentTask.status === 'running' ? 'rotating' : ''">
              <Loading v-if="persistentTask.status === 'running'" />
              <CircleCheck v-else-if="persistentTask.status === 'completed'" color="#67c23a" />
              <CircleClose v-else :color="persistentTask.status === 'partial' ? 'var(--el-color-warning)' : 'var(--el-color-danger)'" />
            </el-icon>
            <span class="persistent-task-title">
              {{ persistentTask.status === 'running' ? 'POC批量验证进行中' : persistentTask.status === 'completed' ? 'POC批量验证已完成' : $t(persistentTask.reason) }}
            </span>
            <el-tag size="small" :type="getPocScopeTagType(persistentTask.scope)">{{ getPocScopeLabel(persistentTask.scope) }}</el-tag>
            <span class="persistent-task-url">{{ persistentTask.urlCount }} 个目标</span>
          </div>
          <div v-if="persistentTask.status === 'running'" class="persistent-task-progress">
            <el-progress
              :percentage="persistentTask.total > 0 ? Math.min(99, Math.floor(persistentTask.completed / persistentTask.total * 100)) : 0"
              :stroke-width="8"
              style="width: 280px;"
            />
            <span class="persistent-task-stat">{{ persistentTask.completed }}/{{ persistentTask.total || '?' }}</span>
          </div>
          <div v-else-if="persistentTask.status === 'completed'" class="persistent-task-result">
            <el-tag type="danger" size="small">漏洞 {{ persistentTask.matched || 0 }} 个</el-tag>
            <el-tag type="info" size="small" style="margin-left: 4px;">共 {{ persistentTask.total || 0 }} 个</el-tag>
          </div>
          <div class="persistent-task-actions">
            <el-button v-if="globalBatchValidateResults.length" type="primary" size="small" @click="showGlobalBatchResultDialog">
              查看结果
            </el-button>
            <el-button type="info" size="small" text @click="dismissPersistentTask">
              <el-icon><Close /></el-icon>
            </el-button>
          </div>
        </div>
      </el-card>
    </div>

    <div class="tabs-with-action">
      <el-tabs v-model="activeTab" @tab-change="handleTabChange" class="flex-grow-tabs">
      <!-- Nuclei默认模板 -->
      <el-tab-pane :label="$t('poc.defaultTemplates')" name="nucleiTemplates">
        <ReadFailure v-if="nucleiTemplateFailed" @retry="loadNucleiTemplates" />
        <el-card v-else>
          <template #header>
            <div class="card-header">
              <span>{{ $t('poc.nucleiTemplateLib') }}</span>
              <span class="card-header-hint">
                {{ $t('poc.totalTemplates', { count: templateStats.total || 0 }) }}
              </span>
              <div class="header-actions">
                <el-button type="primary" size="small" :loading="syncLoading" @click="handleOpenDownloadDialog">
                  <el-icon><Refresh /></el-icon>{{ $t('poc.syncTemplate') }}
                </el-button>
                <el-button type="danger" size="small" plain @click="handleClearTemplates">
                  {{ $t('poc.clearTemplates') }}
                </el-button>
              </div>
            </div>
          </template>
          <p class="tip-text">
            {{ $t('poc.templateLibTip') }}
          </p>
          <!-- 筛选条件（仿官方模板库：每个筛选项带数量统计） -->
          <div class="template-filters">
            <div class="filter-row">
              <div class="filter-row-label">{{ $t('poc.filterSearch') }}</div>
              <div class="filter-row-controls">
                <el-input v-model="templateFilter.keyword" :placeholder="$t('poc.searchAllPlaceholder')" clearable style="width: 320px" @keyup.enter="handleTemplateSearch" />
                <el-select v-model="templateFilter.tag" :aria-label="$t('poc.filterTag')" :placeholder="$t('poc.filterTag')" clearable filterable style="width: 150px" @change="handleTemplateSearch">
                  <el-option v-for="t in templateFacets.tags" :key="t.value" :label="`${t.value} (${t.count})`" :value="t.value" />
                </el-select>
                <el-select v-model="templateFilter.category" :aria-label="$t('poc.filterCategory')" :placeholder="$t('poc.filterCategory')" clearable filterable style="width: 140px" @change="handleTemplateSearch">
                  <el-option v-for="c in templateFacets.categories" :key="c.value" :label="`${c.value} (${c.count})`" :value="c.value" />
                </el-select>
                <el-button type="primary" @click="handleTemplateSearch">{{ $t('common.search') }}</el-button>
                <el-button @click="resetTemplateFilter">{{ $t('common.reset') }}</el-button>
              </div>
            </div>
            <div class="filter-row">
              <div class="filter-row-label">{{ $t('poc.filterLevel') }}</div>
              <div class="facet-group">
                <button
                  v-for="level in severityLevels"
                  :key="level"
                  type="button"
                  class="facet-chip"
                  :class="[`facet-sev-${level}`, { 'is-active': templateFilter.severities.includes(level), 'is-disabled': !templateFilter.severities.includes(level) && severityFacetCount(level) === 0 }]"
                  :disabled="!templateFilter.severities.includes(level) && severityFacetCount(level) === 0"
                  @click="toggleSeverityFacet(level)"
                >
                  <span class="facet-sev-dot" :class="`dot-${level}`"></span>
                  <span class="facet-name">{{ level }}</span>
                  <span class="facet-count">{{ severityFacetCount(level) }}</span>
                </button>
              </div>
            </div>
            <div class="filter-row">
              <div class="filter-row-label">{{ $t('poc.filterProtocol') }}</div>
              <div class="facet-group">
                <button
                  v-for="p in templateFacets.protocols"
                  :key="p.value"
                  type="button"
                  class="facet-chip"
                  :class="{ 'is-active': templateFilter.protocols.includes(p.value) }"
                  @click="toggleProtocolFacet(p.value)"
                >
                  <span class="facet-name">{{ p.value }}</span>
                  <span class="facet-count">{{ p.count }}</span>
                </button>
              </div>
            </div>
            <div class="filter-row">
              <div class="filter-row-label">CVE</div>
              <div class="facet-group">
                <button
                  type="button"
                  class="facet-chip"
                  :class="{ 'is-active': templateFilter.hasCve === true }"
                  @click="toggleCveFacet(true)"
                >
                  <span class="facet-name">{{ $t('poc.cveYes') }}</span>
                  <span class="facet-count">{{ templateFacets.cveTrue }}</span>
                </button>
                <button
                  type="button"
                  class="facet-chip"
                  :class="{ 'is-active': templateFilter.hasCve === false }"
                  @click="toggleCveFacet(false)"
                >
                  <span class="facet-name">{{ $t('poc.cveNo') }}</span>
                  <span class="facet-count">{{ templateFacets.cveFalse }}</span>
                </button>
              </div>
            </div>
            <div class="filter-row">
              <div class="filter-row-label">{{ $t('poc.filterProduct') }}</div>
              <div class="filter-row-controls">
                <el-select
                  v-model="templateFilter.products"
                  :aria-label="$t('poc.productPlaceholder')"
                  :placeholder="$t('poc.productPlaceholder')"
                  multiple
                  filterable
                  clearable
                  collapse-tags
                  collapse-tags-tooltip
                  style="width: 320px"
                  @change="handleTemplateSearch"
                >
                  <el-option v-for="p in templateFacets.products" :key="p.value" :label="`${p.value} (${p.count})`" :value="p.value" />
                </el-select>
              </div>
            </div>
          </div>
          <!-- 批量操作 -->
          <div class="stats-bar" v-if="selectedTemplates.length > 0">
            <el-button
              type="success"
              size="small"
              @click="showTemplateBatchValidateDialog"
            >
              {{ $t('poc.batchValidate') }} ({{ selectedTemplates.length }})
            </el-button>
          </div>
          <!-- 模板列表 -->
          <el-table
            :data="nucleiTemplates"
            stripe
            v-loading="nucleiTemplateLoading"
            v-fit-table max-height="var(--list-height, 55dvh)"
            @selection-change="handleTemplateSelectionChange"
          >
            <el-table-column type="selection" width="45" />
            <el-table-column prop="id" :label="$t('poc.templateId')" width="200" show-overflow-tooltip />
            <el-table-column prop="name" :label="$t('poc.name')" min-width="180" show-overflow-tooltip />
            <el-table-column prop="severity" :label="$t('poc.level')" width="90" sortable :sort-method="sortBySeverity">
              <template #default="{ row }">
                <el-tag :type="getSeverityType(row.severity)" size="small">{{ row.severity }}</el-tag>
              </template>
            </el-table-column>
            <el-table-column prop="protocol" :label="$t('poc.protocol')" width="90">
              <template #default="{ row }">
                <el-tag v-if="row.protocol" effect="plain" size="small">{{ row.protocol }}</el-tag>
                <span v-else>-</span>
                <!-- 高风险类别（code / dos / fuzz）入库默认停用，不参与标签/等级全选 -->
                <el-tooltip v-if="row.disabledReason" :content="$t('poc.defaultDisabledReason', { reason: row.disabledReason })" placement="top">
                  <el-tag type="warning" size="small" style="margin-left: 4px">{{ row.disabledReason }}</el-tag>
                </el-tooltip>
              </template>
            </el-table-column>
            <el-table-column prop="cveIds" :label="'CVE'" width="140">
              <template #default="{ row }">
                <el-tag v-if="row.cveIds && row.cveIds.length" type="danger" effect="plain" size="small">
                  {{ row.cveIds[0] }}{{ row.cveIds.length > 1 ? ` +${row.cveIds.length - 1}` : '' }}
                </el-tag>
                <span v-else>-</span>
              </template>
            </el-table-column>
            <el-table-column prop="product" :label="$t('poc.product')" width="110" show-overflow-tooltip>
              <template #default="{ row }">
                {{ row.product || row.vendor || '-' }}
              </template>
            </el-table-column>
            <el-table-column prop="tags" :label="$t('poc.tags')" min-width="160">
              <template #default="{ row }">
                <el-tag v-for="tag in (row.tags || [])" :key="tag" size="small" style="margin-right: 3px">
                  {{ tag }}
                </el-tag>
                <span v-if="row.tags && row.tags.length > 3" class="more-count">+{{ row.tags.length - 3 }}</span>
              </template>
            </el-table-column>
            <el-table-column prop="author" :label="$t('poc.author')" width="100" show-overflow-tooltip />
            <el-table-column :label="$t('poc.operation')" width="120" fixed="right">
              <template #default="{ row }">
                <el-button type="success" link size="small" @click="showTemplateValidateDialog(row)">{{ $t('poc.validate') }}</el-button>
                <el-button type="primary" link size="small" @click="showTemplateContent(row)">{{ $t('poc.view') }}</el-button>
              </template>
            </el-table-column>
          </el-table>
          <el-pagination
            v-model:current-page="templatePagination.page"
            v-model:page-size="templatePagination.pageSize"
            :total="templatePagination.total"
            :page-sizes="[20, 50, 100]"
            layout="total, sizes, prev, pager, next"
            class="pagination"
            @size-change="loadNucleiTemplates"
            @current-change="loadNucleiTemplates"
          />
        </el-card>
      </el-tab-pane>

      <!-- 标签映射 -->
      <el-tab-pane :label="$t('poc.tagMapping')" name="tagMapping">
        <ReadFailure v-if="tagMappingFailed" @retry="loadTagMappings" />
        <el-card v-else>
          <template #header>
            <div class="card-header">
              <span>{{ $t('poc.appTagMappingConfig') }}</span>
              <span class="card-header-hint">
                {{ $t('poc.totalMappings', { count: tagMappings.length || 0 }) }}
              </span>
              <el-button type="primary" size="small" style="margin-left: auto" @click="showTagMappingForm()">
                <el-icon><Plus /></el-icon>{{ $t('poc.addMapping') }}
              </el-button>
            </div>
          </template>
          <p class="tip-text">
            {{ $t('poc.tagMappingTip') }}
          </p>
          <el-table :data="tagMappings" stripe v-loading="tagMappingLoading" v-fit-table max-height="var(--list-height, 55dvh)">
            <el-table-column prop="appName" :label="$t('poc.appName')" width="180" />
            <el-table-column prop="nucleiTags" :label="$t('poc.pocTags')" min-width="250">
              <template #default="{ row }">
                <el-tag v-for="tag in row.nucleiTags" :key="tag" size="small" style="margin-right: 5px">
                  {{ tag }}
                </el-tag>
              </template>
            </el-table-column>
            <el-table-column prop="description" :label="$t('poc.description')" min-width="150" />
            <el-table-column prop="enabled" :label="$t('poc.status')" width="80">
              <template #default="{ row }">
                <el-tag :type="row.enabled ? 'success' : 'info'" size="small">
                  {{ row.enabled ? $t('poc.enabled') : $t('poc.disabled') }}
                </el-tag>
              </template>
            </el-table-column>
            <el-table-column :label="$t('poc.operation')" width="120">
              <template #default="{ row }">
                <el-button type="primary" link size="small" @click="showTagMappingForm(row)">{{ $t('poc.edit') }}</el-button>
                <el-button type="danger" link size="small" @click="handleDeleteTagMapping(row)">{{ $t('poc.delete') }}</el-button>
              </template>
            </el-table-column>
          </el-table>
        </el-card>
      </el-tab-pane>

      <!-- 自定义POC -->
      <el-tab-pane :label="$t('poc.customPoc')" name="customPoc">
        <ReadFailure v-if="customPocFailed" @retry="loadCustomPocs" />
        <el-card v-else>
          <template #header>
            <div class="card-header">
              <span>{{ $t('poc.customNucleiPoc') }}</span>
              <span class="card-header-hint">
                {{ $t('poc.totalPocs', { count: pocPagination.total || 0 }) }}
              </span>
              <div class="header-actions">
                <el-button type="danger" size="small" plain @click="handleClearAllPocs" :loading="clearPocLoading">
                  <el-icon><Delete /></el-icon>{{ $t('poc.clearPoc') }}
                </el-button>
                <el-button size="small" @click="handleExportPocs" :loading="exportPocLoading">
                  <el-icon><Download /></el-icon>{{ $t('poc.exportPoc') }}
                </el-button>
                <el-button size="small" @click="showImportPocDialog">
                  <el-icon><Upload /></el-icon>{{ $t('poc.importPoc') }}
                </el-button>
                <el-button type="primary" size="small" @click="showCustomPocForm()">
                  <el-icon><Plus /></el-icon>{{ $t('poc.addPoc') }}
                </el-button>
              </div>
            </div>
          </template>
          <!-- 筛选条件（仿默认模板库：每个筛选项带数量统计） -->
          <div class="template-filters">
            <div class="filter-row">
              <div class="filter-row-label">{{ $t('poc.filterSearch') }}</div>
              <div class="filter-row-controls">
                <el-input v-model="customPocFilter.keyword" :placeholder="$t('poc.searchAllPlaceholder')" clearable style="width: 300px" @keyup.enter="handlePocSearch" />
                <el-select v-model="customPocFilter.tag" :aria-label="$t('poc.filterTag')"
                  :placeholder="$t('poc.filterTag')" clearable filterable style="width: 140px" @change="handlePocSearch">
                  <el-option v-for="t in customPocFacets.tags" :key="t.value" :label="`${t.value} (${t.count})`" :value="t.value" />
                </el-select>
                <el-select v-model="customPocFilter.enabled" :aria-label="$t('poc.allStatus')"
                  :placeholder="$t('poc.allStatus')" clearable style="width: 110px" @change="handlePocSearch">
                  <el-option :label="$t('poc.enabled')" :value="true" />
                  <el-option :label="$t('poc.disabled')" :value="false" />
                </el-select>
                <el-button type="primary" @click="handlePocSearch">{{ $t('common.search') }}</el-button>
                <el-button @click="resetCustomPocFilter">{{ $t('common.reset') }}</el-button>
              </div>
            </div>
            <div class="filter-row">
              <div class="filter-row-label">{{ $t('poc.filterLevel') }}</div>
              <div class="facet-group">
                <button
                  v-for="level in severityLevels"
                  :key="level"
                  type="button"
                  class="facet-chip"
                  :class="[`facet-sev-${level}`, { 'is-active': customPocFilter.severities.includes(level), 'is-disabled': !customPocFilter.severities.includes(level) && pocSeverityFacetCount(level) === 0 }]"
                  :disabled="!customPocFilter.severities.includes(level) && pocSeverityFacetCount(level) === 0"
                  @click="togglePocSeverityFacet(level)"
                >
                  <span class="facet-sev-dot" :class="`dot-${level}`"></span>
                  <span class="facet-name">{{ level }}</span>
                  <span class="facet-count">{{ pocSeverityFacetCount(level) }}</span>
                </button>
              </div>
            </div>
            <div class="filter-row" v-if="customPocFacets.protocols.length">
              <div class="filter-row-label">{{ $t('poc.filterProtocol') }}</div>
              <div class="facet-group">
                <button
                  v-for="p in customPocFacets.protocols"
                  :key="p.value"
                  type="button"
                  class="facet-chip"
                  :class="{ 'is-active': customPocFilter.protocols.includes(p.value) }"
                  @click="togglePocProtocolFacet(p.value)"
                >
                  <span class="facet-name">{{ p.value }}</span>
                  <span class="facet-count">{{ p.count }}</span>
                </button>
              </div>
            </div>
            <div class="filter-row" v-if="customPocFacets.cveTrue || customPocFacets.cveFalse">
              <div class="filter-row-label">CVE</div>
              <div class="facet-group">
                <button
                  type="button"
                  class="facet-chip"
                  :class="{ 'is-active': customPocFilter.hasCve === true }"
                  @click="togglePocCveFacet(true)"
                >
                  <span class="facet-name">{{ $t('poc.cveYes') }}</span>
                  <span class="facet-count">{{ customPocFacets.cveTrue }}</span>
                </button>
                <button
                  type="button"
                  class="facet-chip"
                  :class="{ 'is-active': customPocFilter.hasCve === false }"
                  @click="togglePocCveFacet(false)"
                >
                  <span class="facet-name">{{ $t('poc.cveNo') }}</span>
                  <span class="facet-count">{{ customPocFacets.cveFalse }}</span>
                </button>
              </div>
            </div>
            <div class="filter-row" v-if="customPocFacets.products.length">
              <div class="filter-row-label">{{ $t('poc.filterProduct') }}</div>
              <div class="filter-row-controls">
                <el-select
                  v-model="customPocFilter.products"
                  :aria-label="$t('poc.productPlaceholder')"
                  :placeholder="$t('poc.productPlaceholder')"
                  multiple
                  filterable
                  clearable
                  collapse-tags
                  collapse-tags-tooltip
                  style="width: 320px"
                  @change="handlePocSearch"
                >
                  <el-option v-for="p in customPocFacets.products" :key="p.value" :label="`${p.value} (${p.count})`" :value="p.value" />
                </el-select>
              </div>
            </div>
          </div>
          <el-table :data="customPocs" stripe v-loading="customPocLoading" v-fit-table max-height="var(--list-height, 55dvh)">
            <el-table-column prop="templateId" :label="$t('poc.templateId')" width="200" show-overflow-tooltip />
            <el-table-column prop="name" :label="$t('poc.name')" min-width="160" show-overflow-tooltip />
            <el-table-column prop="severity" :label="$t('poc.severityLevel')" width="90" sortable :sort-method="sortBySeverity">
              <template #default="{ row }">
                <el-tag :type="getSeverityType(row.severity)" size="small">{{ row.severity }}</el-tag>
              </template>
            </el-table-column>
            <el-table-column prop="protocol" :label="$t('poc.protocol')" width="90">
              <template #default="{ row }">
                <el-tag v-if="row.protocol" effect="plain" size="small">{{ row.protocol }}</el-tag>
                <span v-else>-</span>
              </template>
            </el-table-column>
            <el-table-column prop="cveIds" :label="'CVE'" width="140">
              <template #default="{ row }">
                <el-tag v-if="row.cveIds && row.cveIds.length" type="danger" effect="plain" size="small">
                  {{ row.cveIds[0] }}{{ row.cveIds.length > 1 ? ` +${row.cveIds.length - 1}` : '' }}
                </el-tag>
                <span v-else>-</span>
              </template>
            </el-table-column>
            <el-table-column prop="tags" :label="$t('poc.tags')" min-width="180">
              <template #default="{ row }">
                <el-tag v-for="tag in row.tags" :key="tag" size="small" style="margin-right: 3px">
                  {{ tag }}
                </el-tag>
                <span v-if="row.tags && row.tags.length > 3" class="more-count">+{{ row.tags.length - 3 }}</span>
              </template>
            </el-table-column>
            <el-table-column prop="enabled" :label="$t('poc.status')" width="80">
              <template #default="{ row }">
                <el-tag :type="row.enabled ? 'success' : 'info'" size="small">
                  {{ row.enabled ? $t('poc.enabled') : $t('poc.disabled') }}
                </el-tag>
              </template>
            </el-table-column>
            <el-table-column :label="$t('poc.operation')" width="300">
              <template #default="{ row }">
                <el-button type="success" link size="small" @click="showPocValidateDialog(row)">{{ $t('poc.validate') }}</el-button>
                <el-button type="warning" link size="small" @click="showScanAssetsDialog(row)">{{ $t('poc.scanAssets') }}</el-button>
                <el-button type="primary" link size="small" @click="showCustomPocForm(row)">{{ $t('poc.edit') }}</el-button>
                <el-button type="danger" link size="small" @click="handleDeleteCustomPoc(row)">{{ $t('poc.delete') }}</el-button>
              </template>
            </el-table-column>
          </el-table>
          <el-pagination
            v-model:current-page="pocPagination.page"
            v-model:page-size="pocPagination.pageSize"
            :total="pocPagination.total"
            :page-sizes="[20, 50, 100]"
            layout="total, sizes, prev, pager, next"
            class="pagination"
            @size-change="loadCustomPocs"
            @current-change="loadCustomPocs"
          />
        </el-card>
      </el-tab-pane>

      <!-- 目录扫描字典 -->
      <el-tab-pane :label="$t('poc.dirscanDict')" name="dirscanDict">
        <ReadFailure v-if="dirscanDictFailed" @retry="loadDirscanDicts" />
        <el-card v-else>
          <template #header>
            <div class="card-header">
              <span>{{ $t('poc.dirscanDictManage') }}</span>
              <span class="card-header-hint">
                {{ $t('poc.totalDicts', { count: dirscanDictPagination.total || 0 }) }}
              </span>
              <div class="header-actions">
                <el-button type="danger" size="small" plain @click="handleClearDirscanDict" :loading="clearDictLoading">
                  <el-icon><Delete /></el-icon>{{ $t('poc.clearCustomDict') }}
                </el-button>
                <el-button type="primary" size="small" @click="showDirscanDictForm()">
                  <el-icon><Plus /></el-icon>{{ $t('poc.addDict') }}
                </el-button>
              </div>
            </div>
          </template>
          <p class="tip-text">
            {{ $t('poc.dirscanDictTip') }}
          </p>
          <el-table :data="dirscanDicts" stripe v-loading="dirscanDictLoading" v-fit-table max-height="var(--list-height, 55dvh)">
            <el-table-column prop="name" :label="$t('poc.dictName')" width="200" />
            <el-table-column prop="description" :label="$t('poc.description')" min-width="200" show-overflow-tooltip />
            <el-table-column prop="pathCount" :label="$t('poc.pathCount')" width="100" />
            <el-table-column prop="isBuiltin" :label="$t('poc.dictType')" :width="locale === 'en-US' ? 110 : 80">
              <template #default="{ row }">
                <el-tag :type="row.isBuiltin ? 'info' : 'success'" size="small">
                  {{ row.isBuiltin ? $t('poc.builtin') : $t('poc.custom') }}
                </el-tag>
              </template>
            </el-table-column>
            <el-table-column prop="enabled" :label="$t('poc.status')" :width="locale === 'en-US' ? 110 : 80">
              <template #default="{ row }">
                <el-tag :type="row.enabled ? 'success' : 'info'" size="small">
                  {{ row.enabled ? $t('poc.enabled') : $t('poc.disabled') }}
                </el-tag>
              </template>
            </el-table-column>
            <el-table-column :label="$t('poc.operation')" width="150">
              <template #default="{ row }">
                <el-button type="primary" link size="small" @click="showDirscanDictForm(row)">{{ $t('poc.edit') }}</el-button>
                <el-button type="danger" link size="small" :disabled="row.isBuiltin !== false" @click="handleDeleteDirscanDict(row)">{{ $t('poc.delete') }}</el-button>
              </template>
            </el-table-column>
          </el-table>
          <el-pagination
            v-model:current-page="dirscanDictPagination.page"
            v-model:page-size="dirscanDictPagination.pageSize"
            :total="dirscanDictPagination.total"
            :page-sizes="[20, 50, 100]"
            layout="total, sizes, prev, pager, next"
            class="pagination"
            @size-change="loadDirscanDicts"
            @current-change="loadDirscanDicts"
          />
        </el-card>
      </el-tab-pane>

      <!-- 子域名字典 -->
      <el-tab-pane :label="$t('poc.subdomainDict')" name="subdomainDict">
        <ReadFailure v-if="subdomainDictFailed" @retry="loadSubdomainDicts" />
        <el-card v-else>
          <template #header>
            <div class="card-header">
              <span>{{ $t('poc.subdomainDictManage') }}</span>
              <span class="text-muted" style="font-size: 13px; margin-left: 10px">
                {{ $t('poc.totalDicts', { count: subdomainDictPagination.total || 0 }) }}
              </span>
              <div class="header-actions">
                <el-button type="danger" size="small" plain @click="handleClearSubdomainDict" :loading="clearSubdomainDictLoading">
                  <el-icon><Delete /></el-icon>{{ $t('poc.clearCustomDict') }}
                </el-button>
                <el-button type="primary" size="small" @click="showSubdomainDictForm()">
                  <el-icon><Plus /></el-icon>{{ $t('poc.addDict') }}
                </el-button>
              </div>
            </div>
          </template>
          <p class="tip-text">
            {{ $t('poc.subdomainDictTip') }}
          </p>
          <el-table :data="subdomainDicts" stripe v-loading="subdomainDictLoading" v-fit-table max-height="var(--list-height, 55dvh)">
            <el-table-column prop="name" :label="$t('poc.dictName')" width="200" />
            <el-table-column prop="description" :label="$t('poc.description')" min-width="200" show-overflow-tooltip />
            <el-table-column prop="wordCount" :label="$t('poc.wordCount')" width="100" />
            <el-table-column prop="isBuiltin" :label="$t('poc.dictType')" :width="locale === 'en-US' ? 110 : 80">
              <template #default="{ row }">
                <el-tag :type="row.isBuiltin ? 'info' : 'success'" size="small">
                  {{ row.isBuiltin ? $t('poc.builtin') : $t('poc.custom') }}
                </el-tag>
              </template>
            </el-table-column>
            <el-table-column prop="enabled" :label="$t('poc.status')" :width="locale === 'en-US' ? 110 : 80">
              <template #default="{ row }">
                <el-tag :type="row.enabled ? 'success' : 'info'" size="small">
                  {{ row.enabled ? $t('poc.enabled') : $t('poc.disabled') }}
                </el-tag>
              </template>
            </el-table-column>
            <el-table-column :label="$t('poc.operation')" width="150">
              <template #default="{ row }">
                <el-button type="primary" link size="small" @click="showSubdomainDictForm(row)">{{ $t('poc.edit') }}</el-button>
                <el-button type="danger" link size="small" :disabled="row.isBuiltin !== false" @click="handleDeleteSubdomainDict(row)">{{ $t('poc.delete') }}</el-button>
              </template>
            </el-table-column>
          </el-table>
          <el-pagination
            v-model:current-page="subdomainDictPagination.page"
            v-model:page-size="subdomainDictPagination.pageSize"
            :total="subdomainDictPagination.total"
            :page-sizes="[20, 50, 100]"
            layout="total, sizes, prev, pager, next"
            class="pagination"
          @size-change="loadSubdomainDicts"
          @current-change="loadSubdomainDicts"
          />
        </el-card>
      </el-tab-pane>

      <!-- 弱口令字典 -->
      <el-tab-pane :label="$t('poc.weakpassDict')" name="weakpassDict">
        <ReadFailure v-if="weakpassDictFailed" @retry="loadWeakpassDicts" />
        <el-card v-else>
          <template #header>
            <div class="card-header">
              <span>{{ $t('poc.weakpassDictManage') }}</span>
              <span class="text-muted" style="font-size: 13px; margin-left: 10px">
                {{ $t('poc.totalDicts', { count: weakpassDictPagination.total || 0 }) }}
              </span>
              <div v-if="isAdmin" class="header-actions">
                <el-button type="danger" size="small" plain @click="handleClearWeakpassDict" :loading="clearWeakpassDictLoading">
                  <el-icon><Delete /></el-icon>{{ $t('poc.clearCustomDict') }}
                </el-button>
                <el-button type="primary" size="small" @click="showWeakpassDictForm()">
                  <el-icon><Plus /></el-icon>{{ $t('poc.addDict') }}
                </el-button>
              </div>
            </div>
          </template>
          <p class="tip-text">
            {{ $t('poc.weakpassDictTip') }}
          </p>
          <el-table :data="weakpassDicts" stripe v-loading="weakpassDictLoading" v-fit-table max-height="var(--list-height, 55dvh)">
            <el-table-column prop="name" :label="$t('poc.dictName')" width="180" />
            <el-table-column prop="description" :label="$t('poc.description')" min-width="150" show-overflow-tooltip />
            <el-table-column prop="service" :label="$t('poc.serviceType')" width="100">
              <template #default="{ row }">
                {{ getServiceLabel(row.service) }}
              </template>
            </el-table-column>
            <el-table-column prop="wordCount" :label="$t('poc.wordCount')" width="80" />
            <el-table-column prop="isBuiltin" :label="$t('poc.dictAttribute')" width="80">
              <template #default="{ row }">
                <el-tag :type="row.isBuiltin ? 'info' : 'success'" size="small">
                  {{ row.isBuiltin ? $t('poc.builtin') : $t('poc.custom') }}
                </el-tag>
              </template>
            </el-table-column>
            <!-- 字典正文即明文凭据：非管理员只读元数据，编辑与删除为管理员操作 -->
            <el-table-column :label="$t('poc.operation')" width="150">
              <template #default="{ row }">
                <el-button v-if="isAdmin" type="primary" link size="small" @click="showWeakpassDictForm(row)">{{ $t('poc.edit') }}</el-button>
                <el-button v-if="isAdmin" type="danger" link size="small" @click="handleDeleteWeakpassDict(row)">{{ $t('poc.delete') }}</el-button>
              </template>
            </el-table-column>
          </el-table>
          <el-pagination
            v-model:current-page="weakpassDictPagination.page"
            v-model:page-size="weakpassDictPagination.pageSize"
            :total="weakpassDictPagination.total"
            :page-sizes="[20, 50, 100]"
            layout="total, sizes, prev, pager, next"
            class="pagination"
            @size-change="loadWeakpassDicts"
            @current-change="loadWeakpassDicts"
          />
        </el-card>
      </el-tab-pane>

      <!-- JSFinder 配置 -->
      <el-tab-pane :label="$t('poc.jsfinderConfigTab')" name="jsfinderConfig">
        <ReadFailure v-if="jsfinderFailed" @retry="loadJSFinderConfigData" />
        <el-card v-else :inert="!jsfinderReady && !jsfinderSaveLoading && !jsfinderResetLoading">
          <template #header>
            <div class="card-header">
              <span>{{ $t('poc.jsfinderConfig') }}</span>
              <InlineFeedback v-bind="listStatus" />
              <div class="header-actions">
                <el-button size="small" @click="handleResetJSFinderConfig" :disabled="!jsfinderReady || jsfinderSaveLoading || jsfinderResetLoading" :loading="jsfinderResetLoading">
                  <el-icon><RefreshLeft /></el-icon>{{ $t('poc.jsfinderResetDefault') }}
                </el-button>
                <el-button type="primary" size="small" @click="handleSaveJSFinderConfig" :disabled="!jsfinderReady || jsfinderSaveLoading || jsfinderResetLoading" :loading="jsfinderSaveLoading">
                  <el-icon><Check /></el-icon>{{ t(listError && !resetError ? 'feedback.saveAgain' : 'poc.save') }}
                </el-button>
              </div>
            </div>
          </template>
          <p class="tip-text">{{ $t('poc.jsfinderConfigTip') }}</p>
          <div class="jsfinder-search-bar">
            <el-input
              v-model="jsfinderSearchQuery"
              :placeholder="$t('poc.jsfinderSearchPlaceholder')"
              clearable
              :prefix-icon="Search"
              size="default"
            />
          </div>
          <el-row :gutter="16" v-loading="jsfinderLoading">
            <el-col :xs="24" :sm="12" :lg="6" v-for="field in jsfinderFields" :key="field.key" style="margin-bottom: 16px">
              <div class="jsfinder-list-card">
                <div class="jsfinder-list-title">
                  {{ $t(field.labelKey) }}
                  <span v-if="matchedLines[field.key].length" class="jsfinder-match-badge">
                    {{ $t('poc.jsfinderMatchCount', { count: matchedLines[field.key].length }) }}
                  </span>
                </div>
                <div class="jsfinder-list-hint">{{ $t(field.hintKey) }}</div>
                <el-input
                  type="textarea"
                  :disabled="!jsfinderReady || jsfinderSaveLoading || jsfinderResetLoading"
                  :model-value="listDrafts[field.key]"
                  @input="val => jsfinderUpdateText(field.key, val)"
                  :autosize="{ minRows: 8, maxRows: 20 }"
                />
                <div v-if="matchedLines[field.key].length" class="jsfinder-match-strip">
                  <span v-for="(line, i) in matchedLines[field.key]" :key="i" class="jsfinder-match-chip">
                    <template v-for="(part, j) in highlightLine(line, jsfinderSearchQuery)" :key="j">
                      <mark v-if="j % 2" class="jsfinder-highlight">{{ part }}</mark>
                      <template v-else>{{ part }}</template>
                    </template>
                  </span>
                </div>
              </div>
            </el-col>
          </el-row>
        </el-card>
      </el-tab-pane>
      </el-tabs>
      <div class="tabs-action-buttons">
        <el-button type="primary" plain size="small" @click="showGlobalBatchValidateDialog">
          <el-icon><Search /></el-icon>{{ $t('poc.batchValidate') }}
        </el-button>
      </div>
    </div>

    <!-- 目录扫描字典编辑对话框 -->
    <AppDrawer v-model="dirscanDictDialogVisible" :title="dirscanDictForm.id ? $t('poc.editDict') : $t('poc.addDictTitle')"
      size="700px" :locked="pendingDictionaries.has(dirscanDictForm)">
      <el-form ref="dirscanDictFormRef" :model="dirscanDictForm" :rules="dirscanDictRules" label-width="100px">
        <el-form-item :label="$t('poc.dictNameLabel')" prop="name">
          <el-input v-model="dirscanDictForm.name" :placeholder="$t('poc.dictNamePlaceholder')" />
        </el-form-item>
        <el-form-item :label="$t('poc.descriptionLabel')">
          <el-input v-model="dirscanDictForm.description" :placeholder="$t('poc.descriptionPlaceholder')" />
        </el-form-item>
        <el-form-item :label="$t('poc.pathListLabel')" prop="content">
          <div style="width: 100%">
            <div class="text-muted hint-text">
              {{ $t('poc.pathListHint') }}
            </div>
            <el-input
              v-model="dirscanDictForm.content"
              type="textarea"
              :rows="15"
              placeholder="/admin&#10;/login&#10;/api&#10;/backup&#10;/.git&#10;/config"
            />
            <div class="text-muted hint-text" style="margin-top: 8px">
              {{ $t('poc.currentPathCount') }}: {{ countDictPaths(dirscanDictForm.content) }}
            </div>
          </div>
        </el-form-item>
        <el-form-item :label="$t('poc.enableLabel')">
          <el-switch v-model="dirscanDictForm.enabled" />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button :disabled="pendingDictionaries.has(dirscanDictForm)" @click="dirscanDictDialogVisible = false">{{ $t('poc.cancel') }}</el-button>
        <el-button type="primary" :loading="pendingDictionaries.has(dirscanDictForm)" @click="handleSaveDirscanDict">{{ $t('poc.save') }}</el-button>
      </template>
    </AppDrawer>

    <!-- 子域名字典编辑对话框 -->
    <AppDrawer v-model="subdomainDictDialogVisible" :title="subdomainDictForm.id ? $t('poc.editDict') : $t('poc.addDictTitle')"
      size="700px" :locked="pendingDictionaries.has(subdomainDictForm)">
      <el-form ref="subdomainDictFormRef" :model="subdomainDictForm" :rules="subdomainDictRules" label-width="100px">
        <el-form-item :label="$t('poc.dictNameLabel')" prop="name">
          <el-input v-model="subdomainDictForm.name" :placeholder="$t('poc.dictNamePlaceholder')" />
        </el-form-item>
        <el-form-item :label="$t('poc.descriptionLabel')">
          <el-input v-model="subdomainDictForm.description" :placeholder="$t('poc.descriptionPlaceholder')" />
        </el-form-item>
        <el-form-item :label="$t('poc.wordListLabel')" prop="content">
          <div style="width: 100%">
            <div class="text-muted hint-text">
              {{ $t('poc.wordListHint') }}
            </div>
            <el-input
              v-model="subdomainDictForm.content"
              type="textarea"
              :rows="15"
              placeholder="www&#10;mail&#10;ftp&#10;admin&#10;api&#10;dev&#10;test"
            />
            <div class="text-muted hint-text" style="margin-top: 8px">
              {{ $t('poc.currentWordCount') }}: {{ countSubdomainWords(subdomainDictForm.content) }}
            </div>
          </div>
        </el-form-item>
        <el-form-item :label="$t('poc.enableLabel')">
          <el-switch v-model="subdomainDictForm.enabled" />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button :disabled="pendingDictionaries.has(subdomainDictForm)" @click="subdomainDictDialogVisible = false">{{ $t('poc.cancel') }}</el-button>
        <el-button type="primary" :loading="pendingDictionaries.has(subdomainDictForm)" @click="handleSaveSubdomainDict">{{ $t('poc.save') }}</el-button>
      </template>
    </AppDrawer>

    <!-- 弱口令字典编辑对话框 -->
    <AppDrawer v-model="weakpassDictDialogVisible" :title="weakpassDictForm.id ? $t('poc.editDict') : $t('poc.addDictTitle')"
      size="700px" :locked="pendingDictionaries.has(weakpassDictForm)">
      <el-form ref="weakpassDictFormRef" :model="weakpassDictForm" :rules="weakpassDictRules" label-width="100px">
        <el-form-item :label="$t('poc.dictNameLabel')" prop="name">
          <el-input v-model="weakpassDictForm.name" :placeholder="$t('poc.dictNamePlaceholder')" />
        </el-form-item>
        <el-form-item :label="$t('poc.descriptionLabel')">
          <el-input v-model="weakpassDictForm.description" :placeholder="$t('poc.descriptionPlaceholder')" />
        </el-form-item>
        <el-form-item :label="$t('poc.serviceType')" prop="service">
          <el-select v-model="weakpassDictForm.service" :placeholder="$t('poc.selectServiceType')" style="width: 200px">
            <el-option v-for="opt in serviceOptions" :key="opt.value" :label="opt.label" :value="opt.value" />
          </el-select>
        </el-form-item>
        <el-form-item :label="$t('poc.wordListLabel')" prop="content">
          <div style="width: 100%">
            <div class="text-muted hint-text">
              {{ $t('poc.weakpassWordListHint') }}
            </div>
            <el-input
              v-model="weakpassDictForm.content"
              type="textarea"
              :rows="15"
              :placeholder="'root:password\nadmin:123456'"
            />
            <div class="text-muted hint-text" style="margin-top: 8px">
              {{ $t('poc.currentWordCount') }}: {{ countWeakpassWords(weakpassDictForm.content) }}
            </div>
          </div>
        </el-form-item>
        <el-form-item :label="$t('poc.enableLabel')">
          <el-switch v-model="weakpassDictForm.enabled" />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button :disabled="pendingDictionaries.has(weakpassDictForm)" @click="weakpassDictDialogVisible = false">{{ $t('poc.cancel') }}</el-button>
        <el-button type="primary" :loading="pendingDictionaries.has(weakpassDictForm)" @click="handleSaveWeakpassDict">{{ $t('poc.save') }}</el-button>
      </template>
    </AppDrawer>

    <!-- 标签映射编辑对话框 -->
    <AppDrawer v-model="tagMappingDialogVisible" :title="tagMappingForm.id ? $t('poc.editMapping') : $t('poc.addMappingTitle')" size="500px">
      <el-form ref="tagMappingFormRef" :model="tagMappingForm" :rules="tagMappingRules" label-width="100px">
        <el-form-item :label="$t('poc.appNameLabel')" prop="appName">
          <el-input v-model="tagMappingForm.appName" :placeholder="$t('poc.appNamePlaceholder')" />
        </el-form-item>
        <el-form-item :label="$t('poc.nucleiTagsLabel')" prop="nucleiTagsInput">
          <el-input 
            v-model="tagMappingForm.nucleiTagsInput" 
            :placeholder="$t('poc.nucleiTagsPlaceholder')"
            style="width: 100%"
          />
          <div class="text-muted hint-text" style="margin-top: 4px;">
            {{ $t('poc.commonTags') }}
          </div>
        </el-form-item>
        <el-form-item :label="$t('poc.descriptionLabel')">
          <el-input v-model="tagMappingForm.description" :placeholder="$t('poc.descriptionPlaceholder')" />
        </el-form-item>
        <el-form-item :label="$t('poc.enableLabel')">
          <el-switch v-model="tagMappingForm.enabled" />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="tagMappingDialogVisible = false">{{ $t('poc.cancel') }}</el-button>
        <el-button type="primary" @click="handleSaveTagMapping">{{ $t('poc.save') }}</el-button>
      </template>
    </AppDrawer>

    <!-- 自定义POC编辑对话框 -->
    <AppDrawer v-model="customPocDialogVisible" :title="customPocForm.id ? $t('poc.editPoc') : $t('poc.addPocTitle')" size="900px">
      <el-form ref="customPocFormRef" :model="customPocForm" :rules="customPocRules" label-width="100px">
        <el-form-item :label="$t('poc.yamlContent')" prop="content">
          <div style="width: 100%">
            <div style="margin-bottom: 8px; display: flex; justify-content: space-between; align-items: center;">
              <span class="text-muted hint-text">{{ $t('poc.yamlHint') }}</span>
              <el-button v-if="isAdmin" type="primary" size="small" @click="showAiAssistDialog" :icon="MagicStick">{{ $t('poc.aiAssist') }}</el-button>
            </div>
            <div class="yaml-editor-wrapper">
              <el-input
                v-model="customPocForm.content"
                type="textarea"
                :rows="18"
                placeholder="Nuclei YAML模板内容"
                @input="parseYamlContent"
              />
            </div>
          </div>
        </el-form-item>
        <el-divider content-position="left">{{ $t('poc.parseResult') }}</el-divider>
        <el-row :gutter="20">
          <el-col :xs="24" :sm="12">
            <el-form-item :label="$t('poc.templateIdLabel')" prop="templateId">
              <el-input v-model="customPocForm.templateId" :placeholder="$t('poc.templateIdParsed')" />
            </el-form-item>
          </el-col>
          <el-col :xs="24" :sm="12">
            <el-form-item :label="$t('poc.nameLabel')" prop="name">
              <el-input v-model="customPocForm.name" :placeholder="$t('poc.nameParsed')" />
            </el-form-item>
          </el-col>
        </el-row>
        <el-row :gutter="20">
          <el-col :xs="24" :sm="12">
            <el-form-item :label="$t('poc.severityLabel')" prop="severity">
              <el-select v-model="customPocForm.severity" style="width: 100%">
                <el-option label="Critical" value="critical" />
                <el-option label="High" value="high" />
                <el-option label="Medium" value="medium" />
                <el-option label="Low" value="low" />
                <el-option label="Info" value="info" />
              </el-select>
            </el-form-item>
          </el-col>
          <el-col :xs="24" :sm="12">
            <el-form-item :label="$t('poc.authorLabel')">
              <el-input v-model="customPocForm.author" :placeholder="$t('poc.authorParsed')" />
            </el-form-item>
          </el-col>
        </el-row>
        <el-form-item :label="$t('poc.tagsLabel')">
          <el-input 
            v-model="customPocForm.tagsInput" 
            :placeholder="$t('poc.tagsParsed')"
            style="width: 100%"
          />
        </el-form-item>
        <el-form-item :label="$t('poc.descriptionLabel')">
          <el-input v-model="customPocForm.description" type="textarea" :rows="2" :placeholder="$t('poc.descriptionParsed')" />
        </el-form-item>
        <el-form-item :label="$t('poc.enableLabel')">
          <el-switch v-model="customPocForm.enabled" />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="customPocDialogVisible = false">{{ $t('poc.cancel') }}</el-button>
        <el-button @click="parseYamlContent">{{ $t('poc.reparseYaml') }}</el-button>
        <el-button type="success" @click="handleValidatePocSyntax" :loading="syntaxValidating">{{ $t('poc.validateSyntax') }}</el-button>
        <el-button type="primary" @click="handleSaveCustomPoc">{{ $t('poc.save') }}</el-button>
      </template>
    </AppDrawer>

    <AppDrawer v-model="aiAssistDialogVisible" :title="$t('poc.aiAssistTitle')" size="700px" append-to-body>
      <el-alert type="info" :closable="false" style="margin-bottom: 15px">
        <template #title>
          {{ $t('poc.aiConfigMovedHint') }}
          <router-link to="/ai-config" class="ai-config-link">{{ $t('navigation.aiConfig') }}</router-link>
        </template>
      </el-alert>

      <el-form label-width="100px">
        <el-form-item :label="$t('poc.vulnDescription')">
          <el-input
            v-model="aiAssistForm.description"
            type="textarea"
            :rows="4"
            :placeholder="$t('poc.vulnDescPlaceholder')"
          />
        </el-form-item>
        <el-form-item :label="$t('poc.vulnType')">
          <el-select v-model="aiAssistForm.vulnType" :placeholder="$t('poc.selectVulnType')" style="width: 100%">
            <el-option :label="$t('poc.vulnTypeSqli')" value="sqli" />
            <el-option :label="$t('poc.vulnTypeXss')" value="xss" />
            <el-option :label="$t('poc.vulnTypeRce')" value="rce" />
            <el-option :label="$t('poc.vulnTypeLfi')" value="lfi" />
            <el-option :label="$t('poc.vulnTypeSsrf')" value="ssrf" />
            <el-option :label="$t('poc.vulnTypeUnauth')" value="unauth" />
            <el-option :label="$t('poc.vulnTypeInfoDisclosure')" value="info-disclosure" />
            <el-option :label="$t('poc.vulnTypeCve')" value="cve" />
            <el-option :label="$t('poc.vulnTypeOther')" value="other" />
          </el-select>
        </el-form-item>
        <el-form-item :label="$t('poc.cveId')" v-if="aiAssistForm.vulnType === 'cve'">
          <el-input v-model="aiAssistForm.cveId" :placeholder="$t('poc.cveIdPlaceholder')" />
        </el-form-item>
        <el-form-item :label="$t('poc.referenceInfo')">
          <el-input
            v-model="aiAssistForm.reference"
            type="textarea"
            :rows="2"
            :placeholder="$t('poc.referencePlaceholder')"
          />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="aiAssistDialogVisible = false">{{ $t('poc.cancel') }}</el-button>
        <el-button type="primary" @click="generatePocWithAi" :loading="aiGenerating">{{ $t('poc.generatePoc') }}</el-button>
      </template>
    </AppDrawer>

    <AppDrawer v-model="importPocDialogVisible" :title="$t('poc.importPocTitle')" size="550px" :locked="importPocLoading">
      <!-- 导入中显示进度 -->
      <div v-if="importPocLoading" class="download-progress">
        <el-progress
          :percentage="importPocProgress"
          :stroke-width="20"
          striped
          striped-flow
        />
        <div class="progress-info">
          <span v-if="importPocStatus === 'extracting'">{{ $t('poc.extracting') }}</span>
          <span v-else-if="importPocStatus === 'importing'">{{ $t('poc.importingPocs') }}</span>
          <span v-if="uploadedFileCount > 0" class="template-count">
            {{ $t('poc.scannedFiles', { count: uploadedFileCount }) }}
          </span>
        </div>
      </div>

      <div v-else-if="importPocResult" role="status" class="import-result">
        <strong>{{ t('poc.importSummary', { ...importPocResult, outcome: t('poc.importOutcome.' + importPocStatus) }) }}</strong>
        <p v-if="importPocResult.unclassifiedCount">{{ t('poc.importUnclassified', importPocResult) }}</p>
        <p v-if="importPocResult.unknownCount || importPocResult.unsentCount">{{ t('poc.importUnconfirmed', importPocResult) }}</p>
        <p v-for="issue in importPocResult.issues" :key="issue.index">
          {{ t('poc.documentIssue', { index: issue.index, reason: t('poc.' + issue.key) }) }}
        </p>
      </div>
      <p v-else-if="importPocError" role="alert" class="error-text">{{ importPocError }}</p>

      <!-- 上传ZIP包 -->
      <template v-else>
        <div class="upload-section">
          <el-checkbox v-model="importPocEnabled" style="margin-bottom: 12px">{{ $t('poc.enableAfterImport') }}</el-checkbox>
          <el-upload
            ref="importPocZipUploadRef"
            drag
            :auto-upload="false"
            :limit="1"
            accept=".zip"
            :on-change="handleImportPocZipChange"
            :on-exceed="handleImportPocZipExceed"
          >
            <el-icon class="el-icon--upload"><Upload /></el-icon>
            <div class="el-upload__text">
              {{ $t('poc.dragZipHere') }} <em>{{ $t('poc.clickToSelect') }}</em>
            </div>
            <template #tip>
              <div class="el-upload__tip">
                {{ $t('poc.pocZipTip') }}
              </div>
            </template>
          </el-upload>
          <div v-if="importPocZipFile" class="selected-file">
            <el-tag type="success">{{ importPocZipFile.name }} ({{ formatFileSize(importPocZipFile.size) }})</el-tag>
          </div>
        </div>
      </template>

      <template #footer>
        <template v-if="importPocResult">
          <el-button type="primary" @click="handleImportPocComplete">{{ $t('poc.done') }}</el-button>
        </template>
        <template v-else-if="importPocStatus === 'failed'">
          <el-button @click="resetImportPocDialog">{{ $t('poc.retry') }}</el-button>
        </template>
        <template v-else-if="!importPocLoading">
          <el-button @click="importPocDialogVisible = false">{{ $t('poc.cancel') }}</el-button>
          <el-button type="primary" @click="handleImportPocZip" :disabled="!importPocZipFile">
            {{ $t('poc.startImport') }}
          </el-button>
        </template>
        <template v-else>
          <el-button disabled>{{ $t('poc.processing') }}...</el-button>
        </template>
      </template>
    </AppDrawer>

    <!-- 查看模板内容对话框 -->
    <AppDrawer v-model="templateContentDialogVisible" :title="currentTemplate.name || $t('poc.templateContent')" size="900px" read-only>
      <el-descriptions :column="2" border size="small" style="margin-bottom: 15px">
        <el-descriptions-item :label="$t('poc.templateId')">{{ currentTemplate.id }}</el-descriptions-item>
        <el-descriptions-item :label="$t('poc.severityLevel')">
          <el-tag :type="getSeverityType(currentTemplate.severity)" size="small">{{ currentTemplate.severity }}</el-tag>
        </el-descriptions-item>
        <el-descriptions-item :label="$t('poc.protocol')">{{ currentTemplate.protocol || '-' }}</el-descriptions-item>
        <el-descriptions-item :label="$t('poc.category')">{{ currentTemplate.category || '-' }}</el-descriptions-item>
        <el-descriptions-item :label="$t('poc.product')">{{ currentTemplate.product || '-' }}</el-descriptions-item>
        <el-descriptions-item :label="$t('poc.vendor')">{{ currentTemplate.vendor || '-' }}</el-descriptions-item>
        <el-descriptions-item :label="'CVE'" :span="2">
          <template v-if="currentTemplate.cveIds && currentTemplate.cveIds.length">
            <el-tag v-for="cve in currentTemplate.cveIds" :key="cve" type="danger" effect="plain" size="small" style="margin-right: 5px">{{ cve }}</el-tag>
          </template>
          <span v-else>-</span>
        </el-descriptions-item>
        <el-descriptions-item :label="$t('poc.author')">{{ currentTemplate.author || '-' }}</el-descriptions-item>
        <el-descriptions-item label="CVSS">{{ currentTemplate.cvssScore || '-' }}</el-descriptions-item>
        <el-descriptions-item :label="$t('poc.tags')" :span="2">
          <el-tag v-for="tag in (currentTemplate.tags || [])" :key="tag" size="small" style="margin-right: 5px">{{ tag }}</el-tag>
        </el-descriptions-item>
        <el-descriptions-item :label="$t('poc.description')" :span="2">{{ currentTemplate.description || '-' }}</el-descriptions-item>
      </el-descriptions>
      <div class="template-content-wrapper">
        <el-input
          v-model="currentTemplate.content"
          type="textarea"
          :rows="20"
          readonly
          style="font-family: 'Consolas', 'Monaco', monospace; font-size: 13px"
        />
      </div>
      <template #footer>
        <el-button @click="templateContentDialogVisible = false">{{ $t('poc.close') }}</el-button>
        <el-button type="primary" @click="clipboard.copy(currentTemplate.content)">{{ t(clipboard.has('copy') ? 'feedback.copied' : 'poc.copyContent') }}</el-button>
      </template>
    </AppDrawer>

    <AppDrawer v-model="downloadTemplateDialogVisible" :title="$t('poc.syncTemplateLib')"
      size="550px" :locked="downloadTemplateLoading">
      <!-- 处理中显示进度 -->
      <div v-if="downloadTemplateLoading" class="download-progress">
        <el-progress 
          :percentage="downloadProgress" 
          :stroke-width="20"
          striped
          striped-flow
        />
        <div class="progress-info">
          <span v-if="downloadStatus === 'downloading'">{{ $t('poc.downloadInProgress') }}</span>
          <span v-else-if="downloadStatus === 'extracting'">{{ $t('poc.extracting') }}</span>
        </div>
      </div>
      <div v-else-if="downloadResult" role="status" class="import-result">
        <strong>{{ t('poc.importSummary', { ...downloadResult, outcome: t('poc.importOutcome.' + downloadStatus) }) }}</strong>
        <p v-if="downloadResult.invalidCount || downloadResult.writeErrorCount">{{ t('poc.importReasons', downloadResult) }}</p>
        <p v-if="downloadResult.unclassifiedCount">{{ t('poc.importUnclassified', downloadResult) }}</p>
        <p v-if="downloadResult.unknownCount || downloadResult.unsentCount">{{ t('poc.importUnconfirmed', downloadResult) }}</p>
      </div>
      <p v-else-if="downloadError" role="alert" class="error-text">{{ downloadError }}</p>
      
      <!-- 上传ZIP包 -->
      <template v-else>
        <div class="upload-section">
          <el-upload
            ref="zipUploadRef"
            drag
            :auto-upload="false"
            :limit="1"
            accept=".zip"
            :on-change="handleZipFileChange"
            :on-remove="resetDownloadDialog"
            :on-exceed="handleZipExceed"
          >
            <el-icon class="el-icon--upload"><Upload /></el-icon>
            <div class="el-upload__text">
              {{ $t('poc.dragZipHere') }} <em>{{ $t('poc.clickToSelect') }}</em>
            </div>
            <template #tip>
              <div class="el-upload__tip">
                {{ $t('poc.zipTip') }}
              </div>
            </template>
          </el-upload>
          <div v-if="selectedZipFile" class="selected-file">
            <el-tag type="success">{{ selectedZipFile.name }} ({{ formatFileSize(selectedZipFile.size) }})</el-tag>
          </div>
          <el-checkbox v-if="selectedZipFile" v-model="syncConfirmed" class="confirm-template-sync">
            {{ t('poc.confirmTemplateSync') }}
          </el-checkbox>
        </div>
      </template>
      
      <template #footer>
        <template v-if="downloadStatus === 'completed'">
          <el-button type="primary" @click="handleUploadComplete">{{ $t('poc.done') }}</el-button>
        </template>
        <template v-else-if="downloadStatus === 'failed' || downloadStatus === 'partial'">
          <el-button @click="downloadTemplateDialogVisible = false">{{ $t('common.close') }}</el-button>
          <el-button @click="resetDownloadDialog">{{ $t('poc.retry') }}</el-button>
        </template>
        <template v-else-if="!downloadTemplateLoading">
          <el-button @click="downloadTemplateDialogVisible = false">{{ $t('poc.cancel') }}</el-button>
          <el-button type="primary" @click="handleUploadZip" :disabled="!selectedZipFile || !syncConfirmed">
            {{ $t('poc.startImport') }}
          </el-button>
        </template>
        <template v-else>
          <el-button disabled>{{ $t('poc.processing') }}...</el-button>
        </template>
      </template>
    </AppDrawer>

    <!-- POC验证对话框 -->
    <AppDrawer v-model="pocValidateDialogVisible" :title="$t('poc.validatePoc')" size="700px" @close="handleValidateDialogClose">
      <el-form label-width="80px">
        <el-form-item :label="$t('poc.pocName')">
          <el-input :value="validatePoc.name" disabled />
        </el-form-item>
        <el-form-item :label="$t('poc.templateId')">
          <el-input :value="validatePoc.templateId" disabled />
        </el-form-item>
        <el-form-item :label="$t('poc.targetUrl')">
          <el-input v-model="pocValidateUrl" :placeholder="$t('poc.targetUrlPlaceholder')" />
        </el-form-item>
      </el-form>
      
      <!-- 执行日志区域 -->
      <div v-if="pocValidateLoading || pocValidateLogs.length > 0" class="validate-logs">
        <div class="logs-header">
          <span>{{ $t('poc.executionLog') }}</span>
          <el-checkbox v-model="pocValidateIncludeDebug" size="small" @change="restartValidationLogs">{{ $t('common.includeDebug') }}</el-checkbox>
          <el-tag v-if="pocValidateLoading" type="warning" size="small">{{ $t('poc.executing') }}</el-tag>
          <el-tag v-else-if="pocValidateResult?.reason" type="warning" size="small">{{ $t(pocValidateResult.reason) }}</el-tag>
          <el-tag v-else-if="pocValidateResult && pocValidateResult.matched" type="success" size="small">{{ $t('poc.vulnFound') }}</el-tag>
          <el-tag v-else-if="pocValidateResult" type="info" size="small">{{ $t('poc.completed') }}</el-tag>
        </div>
        <LogViewer class="logs-content" compact :label="$t('poc.executionLog')" :lines="pocValidateLogs"
          :empty-text="pocValidateLoading ? $t('poc.executing') : $t('container.noLogs')" />
      </div>
      
      <!-- 验证结果区域 -->
      <div v-if="pocValidateResult && !pocValidateLoading" class="validate-result">
        <div class="result-header">
          <el-tag v-if="pocValidateResult.reason" type="warning" size="large">{{ $t(pocValidateResult.reason) }}</el-tag>
          <el-tag v-else :type="pocValidateResult.matched ? 'danger' : 'info'" size="large">
            {{ pocValidateResult.matched ? '✓ ' + $t('poc.vulnFound') : '✗ ' + $t('poc.validateCompleteNoVuln') }}
          </el-tag>
          <el-tag v-if="!pocValidateResult.reason" :type="getSeverityType(pocValidateResult.severity)" size="small" style="margin-left: 10px">
            {{ pocValidateResult.severity }}
          </el-tag>
        </div>
        <pre v-if="!pocValidateResult.reason" class="result-details">{{ pocValidateResult.details }}</pre>
      </div>
      <template #footer>
        <el-button @click="pocValidateDialogVisible = false">{{ $t('poc.close') }}</el-button>
        <el-button type="primary" @click="handleValidatePoc" :loading="pocValidateLoading" :disabled="!pocValidateUrl">{{ $t('poc.validate') }}</el-button>
      </template>
    </AppDrawer>

    <!-- 全局批量验证POC对话框 -->
    <AppDrawer v-model="globalBatchValidateDialogVisible" :title="$t('poc.batchValidatePoc')" size="650px">
      <el-form label-width="100px">
        <el-form-item :label="$t('poc.selectPocType')">
          <el-radio-group v-model="globalBatchScope">
            <el-radio label="all">{{ $t('poc.allPoc') }}</el-radio>
            <el-radio label="template">{{ $t('poc.defaultTemplates') }}</el-radio>
            <el-radio label="custom">{{ $t('poc.customPoc') }}</el-radio>
          </el-radio-group>
        </el-form-item>
        <el-form-item :label="$t('poc.targetUrlLabel')">
          <div style="width: 100%">
            <div style="margin-bottom: 8px; display: flex; align-items: center; gap: 10px;">
              <el-radio-group v-model="globalBatchTargetInputType" size="small">
                <el-radio-button value="text">{{ $t('poc.textInput') }}</el-radio-button>
                <el-radio-button value="file">{{ $t('poc.fileUpload') }}</el-radio-button>
              </el-radio-group>
              <span class="text-muted hint-text">
                {{ globalBatchTargetInputType === 'text' ? $t('poc.oneUrlPerLine') : $t('poc.supportsTxtFile') }}
              </span>
            </div>
            <el-input 
              v-if="globalBatchTargetInputType === 'text'"
              v-model="globalBatchValidateUrls" 
              type="textarea" 
              :rows="5" 
              :placeholder="$t('poc.targetUrlsPlaceholder')"
            />
            <el-upload
              v-else
              ref="globalBatchUrlUploadRef"
              :auto-upload="false"
              :limit="1"
              accept=".txt"
              :on-change="handleGlobalBatchUrlFileChange"
              :on-remove="handleGlobalBatchUrlFileRemove"
              drag
            >
              <el-icon class="el-icon--upload"><upload-filled /></el-icon>
              <div class="el-upload__text">{{ $t('poc.uploadHint') }}</div>
              <template #tip>
                <div class="el-upload__tip">{{ $t('poc.onlyTxtFile') }}</div>
              </template>
            </el-upload>
            <div v-if="globalBatchTargetUrls.length > 0" class="text-success hint-text" style="margin-top: 8px;">
              {{ $t('poc.parsedUrls', { count: globalBatchTargetUrls.length }) }}
            </div>
          </div>
        </el-form-item>
      </el-form>
      <el-alert type="info" :closable="false" show-icon style="margin-top: 10px;">
        <template #title>提交后任务将在后台运行，可在页面顶部查看进度，完成后点击「查看结果」查看详情。</template>
      </el-alert>
      <template #footer>
        <el-button @click="globalBatchValidateDialogVisible = false">{{ $t('poc.close') }}</el-button>
        <el-button type="primary" @click="handleGlobalBatchValidate" :loading="globalBatchValidateLoading" :disabled="globalBatchTargetUrls.length === 0">
          开始验证
        </el-button>
      </template>
    </AppDrawer>

    <!-- 全局批量验证结果对话框 -->
    <AppDrawer v-model="globalBatchResultDialogVisible" :title="$t('poc.batchResultTitle')" size="900px" read-only>
      <el-alert v-if="persistentTask?.reason" type="warning" :title="$t(persistentTask.reason)" :closable="false" />
      <div v-if="globalBatchValidateResults.length > 0" class="batch-validate-results">
        <div class="results-header" style="margin-bottom: 15px;">
          <el-tag type="danger" size="large">发现漏洞: {{ globalBatchValidateResults.filter(r => r.matched).length }}</el-tag>
          <el-tag type="info" size="large" style="margin-left: 8px;">未匹配: {{ globalBatchValidateResults.filter(r => !r.matched).length }}</el-tag>
          <el-dropdown style="margin-left: auto" @command="handleGlobalExportResults">
            <el-button type="success" size="small">
              导出结果<el-icon class="el-icon--right"><arrow-down /></el-icon>
            </el-button>
            <template #dropdown>
              <el-dropdown-menu>
                <el-dropdown-item command="all">{{ $t('poc.exportAll') }}</el-dropdown-item>
                <el-dropdown-item command="matched">{{ $t('poc.exportMatched') }}</el-dropdown-item>
                <el-dropdown-item command="csv">{{ $t('poc.exportCsv') }}</el-dropdown-item>
              </el-dropdown-menu>
            </template>
          </el-dropdown>
        </div>
        <el-table :data="globalBatchValidateResults" max-height="400" stripe>
          <el-table-column prop="pocName" label="模板名称" min-width="150" show-overflow-tooltip />
          <el-table-column prop="severity" label="级别" width="80">
            <template #default="{ row }">
              <el-tag :type="getSeverityType(row.severity)" size="small">{{ row.severity }}</el-tag>
            </template>
          </el-table-column>
          <el-table-column prop="matched" label="结果" width="80">
            <template #default="{ row }">
              <el-tag :type="row.matched ? 'danger' : 'info'" size="small">
                {{ row.matched ? '匹配' : '未匹配' }}
              </el-tag>
            </template>
          </el-table-column>
          <el-table-column prop="matchedUrl" label="匹配URL" min-width="200" show-overflow-tooltip />
        </el-table>
      </div>
      <div v-else>
        <el-empty description="暂无结果" :image-size="80" />
      </div>
      <template #footer>
        <el-button @click="globalBatchResultDialogVisible = false">关闭</el-button>
      </template>
    </AppDrawer>

    <!-- 默认模板批量验证对话框 -->
    <AppDrawer v-model="templateBatchValidateDialogVisible" :title="$t('poc.batchValidatePoc')" size="900px" @close="handleBatchValidateDialogClose">
      <el-form label-width="100px">
        <el-form-item :label="$t('poc.selectedTemplates')">
          <div class="selected-templates">
            <el-tag v-for="tpl in selectedTemplates.slice(0, 10)" :key="tpl.id" size="small" style="margin-right: 5px; margin-bottom: 5px">
              {{ tpl.name || tpl.id }}
            </el-tag>
            <span v-if="selectedTemplates.length > 10" class="text-muted">+{{ selectedTemplates.length - 10 }}</span>
          </div>
        </el-form-item>
        <el-form-item :label="$t('poc.targetUrlLabel')">
          <div style="width: 100%">
            <div style="margin-bottom: 8px; display: flex; align-items: center; gap: 10px;">
              <el-radio-group v-model="batchTargetInputType" size="small">
                <el-radio-button value="text">{{ $t('poc.textInput') }}</el-radio-button>
                <el-radio-button value="file">{{ $t('poc.fileUpload') }}</el-radio-button>
              </el-radio-group>
              <span class="text-muted hint-text">
                {{ batchTargetInputType === 'text' ? $t('poc.oneUrlPerLine') : $t('poc.supportsTxtFile') }}
              </span>
            </div>
            <el-input 
              v-if="batchTargetInputType === 'text'"
              v-model="templateBatchValidateUrls" 
              type="textarea" 
              :rows="5" 
              :placeholder="$t('poc.targetUrlsPlaceholder')"
            />
            <el-upload
              v-else
              ref="batchUrlUploadRef"
              :auto-upload="false"
              :limit="1"
              accept=".txt"
              :on-change="handleBatchUrlFileChange"
              :on-remove="handleBatchUrlFileRemove"
              drag
            >
              <el-icon class="el-icon--upload"><upload-filled /></el-icon>
              <div class="el-upload__text">{{ $t('poc.uploadHint') }}</div>
              <template #tip>
                <div class="el-upload__tip">{{ $t('poc.onlyTxtFile') }}</div>
              </template>
            </el-upload>
            <div v-if="batchTargetUrls.length > 0" class="text-success hint-text" style="margin-top: 8px;">
              {{ $t('poc.parsedUrls', { count: batchTargetUrls.length }) }}
            </div>
          </div>
        </el-form-item>
      </el-form>
      
      <!-- 批量验证进度 -->
      <div v-if="templateBatchValidateLoading || templateBatchValidateProgress.status" class="batch-validate-progress">
        <div class="progress-header">
          <span>{{ $t('poc.validateProgress') }}: {{ templateBatchValidateProgress.completed }}/{{ templateBatchValidateProgress.total }}</span>
          <el-progress 
            :percentage="validationPercentage(templateBatchValidateProgress)"
            :status="templateBatchValidateProgress.status"
          />
        </div>
        
        <!-- 执行日志 -->
        <div class="logs-header">
          <span>{{ $t('poc.executionLog') }}</span>
          <el-checkbox v-model="batchValidateIncludeDebug" size="small" @change="restartBatchLogs">{{ $t('common.includeDebug') }}</el-checkbox>
        </div>
        <LogViewer class="logs-content" compact :label="$t('poc.executionLog')" :lines="templateBatchValidateLogs"
          :empty-text="templateBatchValidateLoading ? $t('poc.executing') : $t('container.noLogs')" />
      </div>
      
      <!-- 批量验证结果 -->
      <div v-if="templateBatchValidateResults.length > 0" class="batch-validate-results">
        <div class="results-header">
          <span>{{ $t('poc.validateResult') }}</span>
          <el-tag type="danger" size="small" style="margin-left: 10px">
            {{ $t('poc.foundVulns') }}: {{ templateBatchValidateResults.filter(r => r.matched).length }}
          </el-tag>
          <el-tag type="info" size="small" style="margin-left: 5px">
            {{ $t('poc.notMatched') }}: {{ templateBatchValidateResults.filter(r => !r.matched).length }}
          </el-tag>
          <el-dropdown style="margin-left: auto" @command="handleExportResults">
            <el-button type="success" size="small">
              {{ $t('poc.exportResult') }}<el-icon class="el-icon--right"><arrow-down /></el-icon>
            </el-button>
            <template #dropdown>
              <el-dropdown-menu>
                <el-dropdown-item command="all">{{ $t('poc.exportAll') }}</el-dropdown-item>
                <el-dropdown-item command="matched">{{ $t('poc.exportMatched') }}</el-dropdown-item>
                <el-dropdown-item command="csv">{{ $t('poc.exportCsv') }}</el-dropdown-item>
              </el-dropdown-menu>
            </template>
          </el-dropdown>
        </div>
        <el-table :data="templateBatchValidateResults" max-height="250" size="small">
          <el-table-column prop="pocName" :label="$t('poc.templateName')" min-width="150" show-overflow-tooltip />
          <el-table-column prop="severity" :label="$t('poc.level')" width="80">
            <template #default="{ row }">
              <el-tag :type="getSeverityType(row.severity)" size="small">{{ row.severity }}</el-tag>
            </template>
          </el-table-column>
          <el-table-column prop="matched" :label="$t('poc.result')" width="80">
            <template #default="{ row }">
              <el-tag :type="row.matched ? 'danger' : 'info'" size="small">
                {{ row.matched ? $t('poc.matched') : $t('poc.notMatched') }}
              </el-tag>
            </template>
          </el-table-column>
          <el-table-column prop="matchedUrl" :label="$t('poc.matchedUrl')" min-width="200" show-overflow-tooltip />
        </el-table>
      </div>
      
      <template #footer>
        <el-button @click="templateBatchValidateDialogVisible = false">{{ $t('poc.close') }}</el-button>
        <el-button type="primary" @click="handleTemplateBatchValidate" :loading="templateBatchValidateLoading" :disabled="batchTargetUrls.length === 0">
          {{ $t('poc.startValidate') }}
        </el-button>
      </template>
    </AppDrawer>

    <!-- 扫描现有资产对话框 -->
    <AppDrawer v-model="scanAssetsDialogVisible" :title="$t('poc.scanExistingAssets')" size="900px" @close="handleScanAssetsDialogClose">
      <el-descriptions :column="2" border size="small" style="margin-bottom: 15px">
        <el-descriptions-item :label="$t('poc.pocName')">{{ scanAssetsPoc.name }}</el-descriptions-item>
        <el-descriptions-item :label="$t('poc.templateId')">{{ scanAssetsPoc.templateId }}</el-descriptions-item>
        <el-descriptions-item :label="$t('poc.severityLevel')">
          <el-tag :type="getSeverityType(scanAssetsPoc.severity)" size="small">{{ scanAssetsPoc.severity }}</el-tag>
        </el-descriptions-item>
        <el-descriptions-item :label="$t('poc.tags')">
          <el-tag v-for="tag in (scanAssetsPoc.tags || [])" :key="tag" size="small" style="margin-right: 3px">{{ tag }}</el-tag>
        </el-descriptions-item>
      </el-descriptions>
      
      <div v-if="!scanAssetsStarted" class="scan-assets-tip">
        <el-alert type="info" :closable="false" show-icon>
          <template #title>
            {{ $t('poc.scanAssetsTip') }}
          </template>
          <template #default>
            <div class="text-muted hint-text" style="margin-top: 5px">
              {{ $t('poc.scanAssetsTipDetail') }}
            </div>
          </template>
        </el-alert>
      </div>
      
      <!-- 扫描进度 -->
      <div v-if="scanAssetsStarted" class="scan-assets-progress">
        <div class="progress-header">
          <span>{{ $t('poc.scanProgress') }}: {{ scanAssetsProgress.completed }}/{{ scanAssetsProgress.total }}</span>
          <el-progress 
            :percentage="validationPercentage(scanAssetsProgress)"
            :status="scanAssetsProgress.status"
          />
          <el-tag v-if="scanAssetsProgress.vulnCount > 0" type="danger" size="small">
            {{ $t('poc.foundVulns') }}: {{ scanAssetsProgress.vulnCount }}
          </el-tag>
        </div>
        
        <!-- 执行日志 -->
        <div class="validate-logs">
          <div class="logs-header">
            <span>{{ $t('poc.executionLog') }}</span>
            <el-checkbox v-model="scanAssetsIncludeDebug" size="small" @change="restartScanAssetsLogs">{{ $t('common.includeDebug') }}</el-checkbox>
            <el-tag v-if="scanAssetsLoading" type="warning" size="small">{{ $t('poc.scanning') }}</el-tag>
            <el-tag v-else type="success" size="small">{{ $t('poc.scanCompleted') }}</el-tag>
          </div>
          <LogViewer class="logs-content" compact :label="$t('poc.executionLog')" :lines="scanAssetsLogs"
            :empty-text="scanAssetsLoading ? $t('poc.scanning') : $t('container.noLogs')" />
        </div>
      </div>
      
      <template #footer>
        <el-button @click="scanAssetsDialogVisible = false">{{ $t('poc.close') }}</el-button>
        <el-button type="primary" @click="handleScanAssets" :loading="scanAssetsLoading" :disabled="scanAssetsLoading">
          {{ scanAssetsStarted ? $t('poc.rescan') : $t('poc.startScan') }}
        </el-button>
      </template>
    </AppDrawer>
    
  </div>
</template>

<script setup>
import AppDrawer from '@/components/common/AppDrawer.vue'
import { useSaveStatus } from '@/composables/useSaveStatus'
import InlineFeedback from '@/components/common/InlineFeedback.vue'
import { useCopyFeedback } from '@/composables/useCopyFeedback'
import { sessionCache } from '@/utils/sessionPrivacy'
import { importTemplateBatches, importCustomBatches } from '@/utils/templateImport'
import { validationReceipt } from '@/utils/validationReceipt'
import { vFitTable } from '@/directives/fitTable'
import ReadFailure from '@/components/common/ReadFailure.vue'
import LogViewer from '@/components/logs/LogViewer.vue'
import { useTableRead, useReadState, readConfig, successfulResponse } from '@/composables/useReadState'
import { usePageRefresh } from '@/composables/usePageRefresh'
import { ref, reactive, computed, onMounted, onUnmounted, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { ElMessageBox } from 'element-plus'
import { feedback } from '@/utils/feedback'
import { Plus, Refresh, ArrowDown, UploadFilled, Upload, Download, Delete, MagicStick, RefreshLeft, Check, Search, Loading, CircleCheck, CircleClose, Close } from '@element-plus/icons-vue'
import { getTagMappingList, saveTagMapping, deleteTagMapping, getCustomPocList, getCustomPocCategories, saveCustomPoc, batchImportCustomPoc, deleteCustomPoc, clearAllCustomPoc, getNucleiTemplateList, getNucleiTemplateCategories, syncNucleiTemplates, clearNucleiTemplates, getNucleiTemplateDetail, validatePoc as validatePocApi, getPocValidationResult, scanAssetsWithPoc, validatePocSyntax, batchValidatePoc } from '@/api/poc'
import { DEFAULT_AI_CONFIG, loadAIConfig, chat, extractYamlBlock } from '@/utils/aiClient'
import { getDirScanDictList, saveDirScanDict, deleteDirScanDict, clearDirScanDict } from '@/api/dirscan'
import { getSubdomainDictList, saveSubdomainDict, deleteSubdomainDict, clearSubdomainDict } from '@/api/subdomain'
import { getWeakpassDictList, saveWeakpassDict, deleteWeakpassDict, clearWeakpassDict } from '@/api/weakpass'
import { getJSFinderConfig, saveJSFinderConfig, resetJSFinderConfig } from '@/api/jsfinder'
import { useUserStore } from '@/stores/user'
import JSZip from 'jszip'
import { saveAs } from 'file-saver'
import { getTaskLogs } from '@/api/task'

const route = useRoute()
const router = useRouter()
const clipboard = useCopyFeedback({ legacy: true })
const { t, locale } = useI18n()
const userStore = useUserStore()

// 有效的tab名称
const validTabs = ['nucleiTemplates', 'tagMapping', 'customPoc', 'dirscanDict', 'subdomainDict', 'weakpassDict', 'jsfinderConfig']

// 从URL获取初始tab
const getInitialTab = () => {
  const tab = route.query.tab
  return validTabs.includes(tab) ? tab : 'nucleiTemplates'
}

const activeTab = ref(getInitialTab())

// 监听路由变化，更新activeTab
watch(() => route.query.tab, (newTab) => {
  if (validTabs.includes(newTab) && newTab !== activeTab.value) {
    activeTab.value = newTab
  }
})

// Nuclei默认模板
const nucleiTemplates = ref([])
const selectedTemplates = ref([])
const templateStats = ref({})
// 严重级别固定展示顺序（官方模板库已无 Unknown 级别）
const severityLevels = ['critical', 'high', 'medium', 'low', 'info']
// 各筛选维度选项 + 数量统计（随筛选条件联动）
const templateFacets = reactive({
  categories: [],
  severities: [],
  protocols: [],
  products: [],
  tags: [],
  cveTrue: 0,
  cveFalse: 0
})
const templateFilter = reactive({
  category: '',
  severities: [],
  protocols: [],
  products: [],
  hasCve: null,
  tag: '',
  keyword: ''
})
const templatePagination = reactive({
  page: 1,
  pageSize: 50,
  total: 0
})
const syncLoading = ref(false)
const syncConfirmed = ref(false)
const templateContentDialogVisible = ref(false)
watch(templateContentDialogVisible, clipboard.reset, { flush: 'sync' })
const currentTemplate = ref({})

// 同步模板（上传ZIP）
const downloadTemplateDialogVisible = ref(false)
const downloadTemplateLoading = ref(false)
const downloadProgress = ref(0)
const downloadStatus = ref('')
const downloadResult = ref(null)
const downloadError = ref('')
const selectedZipFile = ref(null)
const zipUploadRef = ref(null)

// 标签映射
const tagMappings = ref([])
const tagMappingDialogVisible = ref(false)
const tagMappingFormRef = ref()
const tagMappingForm = reactive({
  id: '',
  appName: '',
  nucleiTags: [],
  nucleiTagsInput: '', // 用户输入的逗号分隔标签
  description: '',
  enabled: true
})
const tagMappingRules = computed(() => ({
  appName: [{ required: true, message: t('poc.appNamePlaceholder'), trigger: 'blur' }],
  nucleiTagsInput: [{ required: true, message: t('poc.nucleiTagsPlaceholder'), trigger: 'blur' }]
}))

// 自定义POC
const customPocs = ref([])
const customPocDialogVisible = ref(false)
const syntaxValidating = ref(false) // 语法验证中

// 目录扫描字典
const dirscanDicts = ref([])
const dirscanDictDialogVisible = ref(false)
const dirscanDictFormRef = ref()
const clearDictLoading = ref(false)
const dirscanDictForm = reactive({
  id: '',
  name: '',
  description: '',
  content: '',
  enabled: true
})
const dirscanDictRules = computed(() => ({
  name: [{ required: true, message: t('poc.dictNamePlaceholder'), trigger: 'blur' }],
  content: [{ required: true, message: t('poc.pathListHint'), trigger: 'blur' }]
}))
const dirscanDictPagination = reactive({
  page: 1,
  pageSize: 20,
  total: 0
})

// 子域名字典
const subdomainDicts = ref([])
const subdomainDictDialogVisible = ref(false)
const subdomainDictFormRef = ref()
const clearSubdomainDictLoading = ref(false)
const subdomainDictForm = reactive({
  id: '',
  name: '',
  description: '',
  content: '',
  enabled: true
})
const subdomainDictRules = computed(() => ({
  name: [{ required: true, message: t('poc.dictNamePlaceholder'), trigger: 'blur' }],
  content: [{ required: true, message: t('poc.wordListHint'), trigger: 'blur' }]
}))
const subdomainDictPagination = reactive({
  page: 1,
  pageSize: 20,
  total: 0
})

// 弱口令字典
const weakpassDicts = ref([])
const weakpassDictDialogVisible = ref(false)
const weakpassDictFormRef = ref()
const clearWeakpassDictLoading = ref(false)
const weakpassDictForm = reactive({
  id: '',
  name: '',
  description: '',
  service: 'common',
  content: '',
  enabled: true
})
const weakpassDictRules = computed(() => ({
  name: [{ required: true, message: t('poc.dictNamePlaceholder'), trigger: 'blur' }],
  service: [{ required: true, message: t('poc.selectServiceType'), trigger: 'change' }],
  content: [{ required: true, message: t('poc.wordListHint'), trigger: 'blur' }]
}))
const weakpassDictPagination = reactive({
  page: 1,
  pageSize: 20,
  total: 0
})

// JSFinder 配置
const jsfinderSaveLoading = ref(false)
const jsfinderResetLoading = ref(false)
const jsfinderConfig = reactive({
  highRiskRoutes: [],
  authRequiredKeywords: [],
  sensitiveKeywords: [],
  domainBlacklist: []
})
const jsfinderSearchQuery = ref('')
const listDrafts = reactive({})
const matchedLines = computed(() => {
  const q = jsfinderSearchQuery.value.toLowerCase()
  return Object.fromEntries(Object.entries(jsfinderConfig).map(([key, items]) =>
    [key, q ? items.filter(item => item.toLowerCase().includes(q)) : []]
  ))
})
const jsfinderFields = [
  { key: 'highRiskRoutes', labelKey: 'poc.jsfinderHighRiskRoutes', hintKey: 'poc.jsfinderHighRiskRoutesHint' },
  { key: 'authRequiredKeywords', labelKey: 'poc.jsfinderAuthRequiredKeywords', hintKey: 'poc.jsfinderAuthRequiredKeywordsHint' },
  { key: 'sensitiveKeywords', labelKey: 'poc.jsfinderSensitiveKeywords', hintKey: 'poc.jsfinderSensitiveKeywordsHint' },
  { key: 'domainBlacklist', labelKey: 'poc.jsfinderDomainBlacklist', hintKey: 'poc.jsfinderDomainBlacklistHint' }
]

// 服务类型选项
const serviceOptions = [
  { value: 'common', label: '通用' },
  { value: 'ssh', label: 'SSH' },
  { value: 'mysql', label: 'MySQL' },
  { value: 'redis', label: 'Redis' },
  { value: 'mongodb', label: 'MongoDB' },
  { value: 'postgresql', label: 'PostgreSQL' },
  { value: 'mssql', label: 'MSSQL' },
  { value: 'ftp', label: 'FTP' },
  { value: 'oracle', label: 'Oracle' },
  { value: 'smb', label: 'SMB' },
  { value: 'mqtt', label: 'MQTT' }
]

// AI辅助编写POC
const aiAssistDialogVisible = ref(false)
const aiGenerating = ref(false)
let editorRevision = 0
// Closing and reopening in one tick must still revoke the previous reply.
watch(aiAssistDialogVisible, visible => {
  if (!visible) {
    editorRevision++
    aiGenerating.value = false
  }
}, { flush: 'sync' })
watch(customPocDialogVisible, visible => {
  if (!visible) aiAssistDialogVisible.value = false
}, { flush: 'sync' })
onUnmounted(() => { editorRevision++ })
const aiAssistForm = reactive({
  description: '',
  vulnType: '',
  cveId: '',
  reference: ''
})

// AI配置（含明文 apiKey，接口仅对管理员开放，故 AI 辅助能力也限管理员）
const isAdmin = computed(() => userStore.role === 'admin' || userStore.role === 'superadmin')
const aiConfig = ref({ ...DEFAULT_AI_CONFIG })

async function loadAiConfig() {
  if (!isAdmin.value) return
  aiConfig.value = await loadAIConfig()
}

// 自定义POC筛选条件
const customPocFilter = reactive({
  keyword: '',
  severities: [],
  protocols: [],
  products: [],
  hasCve: null,
  tag: '',
  enabled: null
})
// 自定义POC各筛选维度选项 + 数量统计（随筛选条件联动）
const customPocFacets = reactive({
  severities: [],
  protocols: [],
  products: [],
  tags: [],
  cveTrue: 0,
  cveFalse: 0
})

// 导入POC
const importPocDialogVisible = ref(false)
const importPocEnabled = ref(true)
const importPocLoading = ref(false)
const uploadedFileCount = ref(0)
const importPocZipFile = ref(null)
const importPocZipUploadRef = ref(null)
const importPocProgress = ref(0)
const importPocStatus = ref('')
const importPocResult = ref(null)
const importPocError = ref('')
const exportPocLoading = ref(false)
const clearPocLoading = ref(false)
const customPocFormRef = ref()
const customPocForm = reactive({
  id: '',
  name: '',
  templateId: '',
  severity: 'medium',
  tags: [],
  tagsInput: '', // 用户输入的逗号分隔标签
  author: '',
  description: '',
  content: '',
  enabled: true
})
// AI生成的POC临时保存（关闭对话框后保留，直到生成新的POC或保存成功）
const aiGeneratedPocCache = ref('')
const customPocRules = computed(() => ({
  name: [{ required: true, message: t('poc.nameParsed'), trigger: 'blur' }],
  templateId: [{ required: true, message: t('poc.templateIdParsed'), trigger: 'blur' }],
  severity: [{ required: true, message: t('poc.severityLabel'), trigger: 'change' }],
  content: [{ required: true, message: t('poc.yamlContent'), trigger: 'blur' }]
}))
const pocPagination = reactive({
  page: 1,
  pageSize: 20,
  total: 0
})

// POC验证
const pocValidateDialogVisible = ref(false)
const validatePoc = ref({})
const pocValidateUrl = ref('')
const pocValidateResult = ref(null)
const pocValidateLoading = ref(false)
const pocValidateLogs = ref([])
const pocValidateIncludeDebug = ref(false)
let logPollTimer = null
let logPollLastCount = 0
let currentTaskId = null

// 扫描现有资产
const scanAssetsDialogVisible = ref(false)
const scanAssetsPoc = ref({})
const scanAssetsLoading = ref(false)
const scanAssetsStarted = ref(false)
const scanAssetsLogs = ref([])
const scanAssetsIncludeDebug = ref(false)
const scanAssetsProgress = reactive({
  status: '',
  total: 0,
  completed: 0,
  vulnCount: 0
})
let scanAssetsTaskIds = []
let scanAssetsLogPollTimer = null
let scanAssetsLogLastCount = 0
let scanAssetsPollTimer = null

// 默认模板批量验证
const templateBatchValidateDialogVisible = ref(false)
const templateBatchValidateUrls = ref('') // 多行URL文本
const batchTargetInputType = ref('text') // 输入类型: text 或 file
const batchUrlUploadRef = ref(null)
const templateBatchValidateLoading = ref(false)
const templateBatchValidateLogs = ref([])
const templateBatchValidateResults = ref([])
const batchValidateIncludeDebug = ref(false)
const templateBatchValidateProgress = reactive({ total: 0, completed: 0, status: '' })
const currentBatchTaskIds = ref([]) // 当前批次的任务ID列表
let batchLogPollTimer = null
let batchLogLastCount = 0
let batchPollTimer = null
let currentBatchId = null

// 全局批量验证（Tab右侧按钮）
const globalBatchValidateDialogVisible = ref(false)
const globalBatchResultDialogVisible = ref(false)
const globalBatchScope = ref('all')
const globalBatchValidateUrls = ref('')
const globalBatchTargetInputType = ref('text')
const globalBatchUrlUploadRef = ref(null)
const globalBatchValidateLoading = ref(false)
let globalBatchPollTimer = null
const batchCache = sessionCache('poc')

// 常驻任务状态（页面顶部进度条）
const persistentTask = ref(null)
const globalBatchValidateResults = computed(() => persistentTask.value?.results || [])

// 计算属性：解析全局批量URL为数组
const globalBatchTargetUrls = computed(() => {
  if (!globalBatchValidateUrls.value) return []
  const urls = globalBatchValidateUrls.value
    .split('\n')
    .map(url => url.trim())
    .filter(url => url && (url.startsWith('http://') || url.startsWith('https://')))
  return [...new Set(urls)]
})

// 计算属性：解析多行URL为数组（自动去重）
const batchTargetUrls = computed(() => {
  if (!templateBatchValidateUrls.value) return []
  const urls = templateBatchValidateUrls.value
    .split('\n')
    .map(url => url.trim())
    .filter(url => url && (url.startsWith('http://') || url.startsWith('https://')))
  // 使用Set去重
  return [...new Set(urls)]
})

const { loading: nucleiTemplateLoading, failed: nucleiTemplateFailed, load: nucleiTemplateRead } = useTableRead(nucleiTemplates, templatePagination)
const { loading: tagMappingLoading, failed: tagMappingFailed, load: tagMappingRead } = useTableRead(tagMappings)
const { loading: customPocLoading, failed: customPocFailed, load: customPocRead } = useTableRead(customPocs, pocPagination)
const { loading: dirscanDictLoading, failed: dirscanDictFailed, load: dirscanDictRead } = useTableRead(dirscanDicts, dirscanDictPagination)
const { loading: subdomainDictLoading, failed: subdomainDictFailed, load: subdomainDictRead } = useTableRead(subdomainDicts, subdomainDictPagination)
const { loading: weakpassDictLoading, failed: weakpassDictFailed, load: weakpassDictRead } = useTableRead(weakpassDicts, weakpassDictPagination)
const { loading: jsfinderLoading, failed: jsfinderFailed, ready: jsfinderReady, run: jsfinderRead } = useReadState()

onMounted(() => {
  // 如果URL没有tab参数，添加默认的tab参数
  if (!route.query.tab) {
    router.replace({ query: { ...route.query, tab: activeTab.value } })
  }
  // 加载AI配置
  loadAiConfig()
  // 恢复持久化的批量验证任务
  restorePersistentTask()
  // 根据当前tab加载数据
  handleTabChange(activeTab.value)
})

function handleTabChange(tab) {
  // Tab切换时更新URL
  router.replace({ query: { ...route.query, tab: tab } })
  loadTab(tab)
}

usePageRefresh(() => Promise.all([loadAiConfig(), loadTab(activeTab.value, true)]))

function loadTab(tab, force = false) {
  if (tab === 'nucleiTemplates' && (force || !nucleiTemplates.value.length)) {
    return Promise.all([loadNucleiTemplateCategories(), loadNucleiTemplates()])
  } else if (tab === 'tagMapping' && (force || !tagMappings.value.length)) {
    return loadTagMappings()
  } else if (tab === 'customPoc' && (force || !customPocs.value.length)) {
    return Promise.all([loadCustomPocs(), loadCustomPocFacets()])
  } else if (tab === 'dirscanDict' && (force || !dirscanDicts.value.length)) {
    return loadDirscanDicts()
  } else if (tab === 'subdomainDict' && (force || !subdomainDicts.value.length)) {
    return loadSubdomainDicts()
  } else if (tab === 'weakpassDict' && (force || !weakpassDicts.value.length)) {
    return loadWeakpassDicts()
  } else if (tab === 'jsfinderConfig' && (force || !jsfinderReady.value)) {
    return loadJSFinderConfigData()
  }
}

async function loadNucleiTemplateCategories() {
  try {
    const res = await getNucleiTemplateCategories(buildTemplateFilterPayload())
    if (res.code === 0) {
      templateFacets.categories = res.categories || []
      templateFacets.severities = res.severities || []
      templateFacets.protocols = res.protocols || []
      templateFacets.products = res.products || []
      templateFacets.tags = res.tags || []
      templateFacets.cveTrue = res.cveStats?.true || 0
      templateFacets.cveFalse = res.cveStats?.false || 0
      templateStats.value = res.stats || {}
    }
  } catch (e) {
    console.error('Failed to load template categories:', e)
  }
}

function buildTemplateFilterPayload() {
  return {
    category: templateFilter.category,
    tag: templateFilter.tag,
    keyword: templateFilter.keyword,
    severities: [...templateFilter.severities],
    protocols: [...templateFilter.protocols],
    products: [...templateFilter.products],
    hasCve: templateFilter.hasCve
  }
}

function loadNucleiTemplates() {
  return nucleiTemplateRead(() => getNucleiTemplateList({
    ...buildTemplateFilterPayload(),
    page: templatePagination.page,
    pageSize: templatePagination.pageSize
  }), () => { selectedTemplates.value = [] })
}

// 应用筛选（重置到第一页，列表与分面计数同时刷新）
function handleTemplateSearch() {
  templatePagination.page = 1
  loadNucleiTemplates()
  loadNucleiTemplateCategories()
}

function severityFacetCount(level) {
  const item = templateFacets.severities.find(s => s.value === level)
  return item ? item.count : 0
}

function toggleSeverityFacet(level) {
  const idx = templateFilter.severities.indexOf(level)
  if (idx >= 0) {
    templateFilter.severities.splice(idx, 1)
  } else {
    templateFilter.severities.push(level)
  }
  handleTemplateSearch()
}

function toggleProtocolFacet(protocol) {
  const idx = templateFilter.protocols.indexOf(protocol)
  if (idx >= 0) {
    templateFilter.protocols.splice(idx, 1)
  } else {
    templateFilter.protocols.push(protocol)
  }
  handleTemplateSearch()
}

// CVE true/false 为互斥选择，再次点击取消
function toggleCveFacet(val) {
  templateFilter.hasCve = templateFilter.hasCve === val ? null : val
  handleTemplateSearch()
}

function resetTemplateFilter() {
  templateFilter.category = ''
  templateFilter.severities = []
  templateFilter.protocols = []
  templateFilter.products = []
  templateFilter.hasCve = null
  templateFilter.tag = ''
  templateFilter.keyword = ''
  handleTemplateSearch()
}

// 打开同步模板对话框
function handleOpenDownloadDialog() {
  resetDownloadDialog()
  downloadTemplateDialogVisible.value = true
}

// 重置上传对话框状态
function resetDownloadDialog() {
  downloadTemplateLoading.value = false
  downloadProgress.value = 0
  downloadStatus.value = ''
  downloadResult.value = null
  syncConfirmed.value = false
  downloadError.value = ''
  selectedZipFile.value = null
  if (zipUploadRef.value) {
    zipUploadRef.value.clearFiles()
  }
}

// 格式化文件大小
function formatFileSize(bytes) {
  if (bytes < 1024) return bytes + ' B'
  if (bytes < 1024 * 1024) return (bytes / 1024).toFixed(1) + ' KB'
  return (bytes / (1024 * 1024)).toFixed(1) + ' MB'
}

// 处理ZIP文件选择
function handleZipFileChange(file) {
  syncConfirmed.value = false
  if (file.raw.type !== 'application/zip' && !file.name.endsWith('.zip')) {
    feedback.error(t('poc.onlyZipAllowed'))
    zipUploadRef.value?.clearFiles()
    selectedZipFile.value = null
    return
  }
  selectedZipFile.value = file.raw
}

function handleZipExceed() {
  feedback.warning(t('poc.onlyOneFile'))
}

// 上传ZIP包并解析
async function handleUploadZip() {
  if (!selectedZipFile.value || !syncConfirmed.value || downloadTemplateLoading.value) return
  
  downloadTemplateLoading.value = true
  downloadStatus.value = 'extracting'
  downloadProgress.value = 10
  
  try {
    const zip = await JSZip.loadAsync(selectedZipFile.value)
    downloadProgress.value = 30
    
    // 查找所有yaml文件
    const yamlFiles = []
    const filePromises = []
    
    zip.forEach((relativePath, zipEntry) => {
      if (!zipEntry.dir && (relativePath.endsWith('.yaml') || relativePath.endsWith('.yml'))) {
        // 跳过隐藏文件和特殊目录
        if (relativePath.includes('/.') || relativePath.startsWith('.')) return
        filePromises.push(
          zipEntry.async('string').then(content => {
            yamlFiles.push({ path: relativePath, content })
          })
        )
      }
    })
    
    await Promise.all(filePromises)
    downloadProgress.value = 60
    
    if (yamlFiles.length === 0) {
      downloadStatus.value = 'failed'
      downloadError.value = t('poc.noTemplatesInZip')
      return
    }
    
    // 批量同步到数据库
    downloadStatus.value = 'downloading'
    downloadProgress.value = 70

    const result = await importTemplateBatches(yamlFiles, syncNucleiTemplates, processed => {
      downloadProgress.value = 70 + Math.floor((processed / yamlFiles.length) * 30)
    })
    downloadResult.value = result
    downloadStatus.value = result.status
    if (result.successCount || result.unknownCount) {
      loadNucleiTemplateCategories()
      loadNucleiTemplates()
    }
  } catch {
    downloadStatus.value = 'failed'
    downloadError.value = t('poc.zipParseFailed')
  } finally {
    downloadTemplateLoading.value = false
  }
}

// 已在收到回执时刷新列表，关闭对话框不改变导入结论。
function handleUploadComplete() {
  downloadTemplateDialogVisible.value = false
  resetDownloadDialog()
}

// 清空模板
async function handleClearTemplates() {
  try {
    await ElMessageBox.confirm(t('poc.confirmClearTemplates'), t('common.warning'), { 
      type: 'error', 
      confirmButtonText: t('poc.confirmClearTemplatesBtn'), 
      cancelButtonText: t('poc.cancel') 
    })
  } catch {
    return
  }
  
  syncLoading.value = true
  try {
    const res = await clearNucleiTemplates()
    if (res.code === 0) {
      feedback.success(res.msg || t('poc.clearSuccess'))
      loadNucleiTemplateCategories()
      loadNucleiTemplates()
    } else {
      feedback.error(res.msg || t('poc.clearFailed'))
    }
  } catch (e) {
    feedback.error(t('poc.clearFailed'))
  } finally {
    syncLoading.value = false
  }
}

async function showTemplateContent(row) {
  // 需要从API获取完整内容
  const res = await getNucleiTemplateDetail({ templateId: row.id })
  if (res.code === 0 && res.data) {
    currentTemplate.value = res.data
    // 如果内容为空，提示用户强制同步
    if (!res.data.content) {
      currentTemplate.value.content = '# YAML内容为空\n# 请点击"同步模板" -> "从本地文件夹导入"来更新模板内容'
    }
  } else {
    currentTemplate.value = { ...row, content: '加载失败，请重试' }
  }
  templateContentDialogVisible.value = true
}

function loadTagMappings() {
  return tagMappingRead(() => getTagMappingList())
}

function buildCustomPocFilterPayload() {
  return {
    tag: customPocFilter.tag,
    keyword: customPocFilter.keyword,
    enabled: customPocFilter.enabled,
    severities: [...customPocFilter.severities],
    protocols: [...customPocFilter.protocols],
    products: [...customPocFilter.products],
    hasCve: customPocFilter.hasCve
  }
}

async function loadCustomPocFacets() {
  try {
    const res = await getCustomPocCategories(buildCustomPocFilterPayload())
    if (res.code === 0) {
      customPocFacets.severities = res.severities || []
      customPocFacets.protocols = res.protocols || []
      customPocFacets.products = res.products || []
      customPocFacets.tags = res.tags || []
      customPocFacets.cveTrue = res.cveStats?.true || 0
      customPocFacets.cveFalse = res.cveStats?.false || 0
    }
  } catch (e) {
    console.error('Failed to load custom poc facets:', e)
  }
}

// 应用筛选（重置到第一页，列表与分面计数同时刷新）
function handlePocSearch() {
  pocPagination.page = 1
  loadCustomPocs()
  loadCustomPocFacets()
}

function pocSeverityFacetCount(level) {
  const item = customPocFacets.severities.find(s => s.value === level)
  return item ? item.count : 0
}

function togglePocSeverityFacet(level) {
  const idx = customPocFilter.severities.indexOf(level)
  if (idx >= 0) {
    customPocFilter.severities.splice(idx, 1)
  } else {
    customPocFilter.severities.push(level)
  }
  handlePocSearch()
}

function togglePocProtocolFacet(protocol) {
  const idx = customPocFilter.protocols.indexOf(protocol)
  if (idx >= 0) {
    customPocFilter.protocols.splice(idx, 1)
  } else {
    customPocFilter.protocols.push(protocol)
  }
  handlePocSearch()
}

// CVE true/false 为互斥选择，再次点击取消
function togglePocCveFacet(val) {
  customPocFilter.hasCve = customPocFilter.hasCve === val ? null : val
  handlePocSearch()
}

function loadCustomPocs() {
  return customPocRead(() => getCustomPocList({
    ...buildCustomPocFilterPayload(),
    page: pocPagination.page,
    pageSize: pocPagination.pageSize
  }))
}

// 重置自定义POC筛选条件
function resetCustomPocFilter() {
  customPocFilter.keyword = ''
  customPocFilter.severities = []
  customPocFilter.protocols = []
  customPocFilter.products = []
  customPocFilter.hasCve = null
  customPocFilter.tag = ''
  customPocFilter.enabled = null
  handlePocSearch()
}

function showTagMappingForm(row = null) {
  if (row) {
    Object.assign(tagMappingForm, {
      id: row.id,
      appName: row.appName,
      nucleiTags: row.nucleiTags || [],
      nucleiTagsInput: (row.nucleiTags || []).join(', '), // 转换为逗号分隔字符串
      description: row.description,
      enabled: row.enabled
    })
  } else {
    Object.assign(tagMappingForm, {
      id: '',
      appName: '',
      nucleiTags: [],
      nucleiTagsInput: '',
      description: '',
      enabled: true
    })
  }
  tagMappingDialogVisible.value = true
}

async function handleSaveTagMapping() {
  await tagMappingFormRef.value.validate()
  // 将逗号分隔的字符串转换为数组
  const tagsArray = tagMappingForm.nucleiTagsInput
    .split(/[,，]/) // 支持中英文逗号
    .map(tag => tag.trim())
    .filter(tag => tag !== '')
  
  const submitData = {
    id: tagMappingForm.id,
    appName: tagMappingForm.appName,
    nucleiTags: tagsArray,
    description: tagMappingForm.description,
    enabled: tagMappingForm.enabled
  }
  
  const res = await saveTagMapping(submitData)
  if (res.code === 0) {
    feedback.success(t('poc.saveSuccess'), 'rule-mapping-save')
    tagMappingDialogVisible.value = false
    loadTagMappings()
  } else {
    feedback.error(res.msg || t('common.operationFailed'), 'rule-mapping-save')
  }
}

async function confirmedDeletion(receipt) {
  let res
  try {
    res = await receipt
  } catch (error) {
    // Axios failures with request config already have a localized interceptor notice.
    if (!error?.config && !error?.sessionExpiredHandled && error?.code !== 401) feedback.error(t('common.deleteUnconfirmed'))
    return false
  }
  if (successfulResponse(res)) return true
  feedback.error(t(res?.code === 403 || res?.data?.code === 403 ? 'error.forbidden' : 'common.deleteFailed'))
  return false
}

async function handleDeleteTagMapping(row) {
  await ElMessageBox.confirm(t('poc.confirmDeleteMapping'), t('common.tip'), { type: 'warning' })
  if (await confirmedDeletion(deleteTagMapping({ id: row.id }))) {
    feedback.success(t('poc.deleteSuccess'))
    loadTagMappings()
  }
}

function showCustomPocForm(row = null) {
  aiAssistDialogVisible.value = false
  if (row) {
    Object.assign(customPocForm, {
      id: row.id,
      name: row.name,
      templateId: row.templateId,
      severity: row.severity,
      tags: row.tags || [],
      tagsInput: (row.tags || []).join(', '), // 转换为逗号分隔字符串
      author: row.author,
      description: row.description,
      content: row.content,
      enabled: row.enabled
    })
  } else {
    // 新建时检查是否有AI生成的缓存
    const cachedContent = aiGeneratedPocCache.value
    Object.assign(customPocForm, {
      id: '',
      name: '',
      templateId: '',
      severity: 'medium',
      tags: [],
      tagsInput: '',
      author: '',
      description: '',
      content: cachedContent || getNucleiTemplate(),
      enabled: true
    })
    // 自动解析内容
    parseYamlContent()
  }
  customPocDialogVisible.value = true
}

function validationMessage(res, fallback = 'poc.validationUnknown') {
  if (res?.code === 503) return t('poc.validationUnavailable')
  if (res?.code === 504) return t('poc.validationTimeout')
  if (res?.code === 499) return t('poc.validationCancelled')
  if (res?.code === 400 && res.msg === '内容必须是单个 YAML 对象') return t('poc.invalidDocument')
  if (res?.code === 400 && res.msg === 'POC内容不能为空') return t('poc.pleaseEnterPocContent')
  if (res?.code === 500 && res.msg === '无法确认校验结果') return t('poc.validationUnknown')
  return t(fallback)
}

// 验证POC语法
async function handleValidatePocSyntax() {
  if (!customPocForm.content) {
    feedback.warning(t('poc.pleaseEnterPocContent'))
    return
  }
  
  syntaxValidating.value = true
  try {
    const res = await validatePocSyntax({ content: customPocForm.content })
    if (res?.code === 0 && res.data === undefined && res.valid === true && !res.error) {
      feedback.success(t('poc.syntaxValidatePass'))
    } else {
      feedback.error(validationMessage(res))
    }
  } catch {
    feedback.error(t('poc.validationUnknown'))
  } finally {
    syntaxValidating.value = false
  }
}

async function handleSaveCustomPoc() {
  await customPocFormRef.value.validate()
  // 将逗号分隔的字符串转换为数组
  const tagsArray = customPocForm.tagsInput
    .split(/[,，]/) // 支持中英文逗号
    .map(tag => tag.trim())
    .filter(tag => tag !== '')
  
  const submitData = {
    id: customPocForm.id,
    name: customPocForm.name,
    templateId: customPocForm.templateId,
    severity: customPocForm.severity,
    tags: tagsArray,
    author: customPocForm.author,
    description: customPocForm.description,
    content: customPocForm.content,
    enabled: customPocForm.enabled
  }
  
  let res
  try {
    res = await saveCustomPoc(submitData)
  } catch {
    return feedback.error(t('poc.saveFailed'), 'rule-save')
  }
  // 保存只返回业务码和提示，嵌套结果或校验回执都不能确认草稿已写入。
  if (res?.code !== 0 || res.data !== undefined || res.valid !== undefined || res.error) {
    return feedback.error(validationMessage(res, 'poc.saveFailed'), 'rule-save')
  }
  feedback.success(t('poc.saveSuccess'), 'rule-save')
  customPocDialogVisible.value = false
  aiGeneratedPocCache.value = ''
  handlePocSearch()
}

async function handleDeleteCustomPoc(row) {
  await ElMessageBox.confirm(t('poc.confirmDeletePoc'), t('common.tip'), { type: 'warning' })
  if (await confirmedDeletion(deleteCustomPoc({ id: row.id }))) {
    feedback.success(t('poc.deleteSuccess'))
    handlePocSearch()
  }
}

// ==================== 导出POC相关函数 ====================

// 导出所有自定义POC（每个POC一个文件，打包成ZIP）
async function handleExportPocs() {
  if (exportPocLoading.value) return
  if (customPocs.value.length === 0) {
    feedback.warning(t('poc.noPocToExport'))
    return
  }
  
  exportPocLoading.value = true
  
  try {
    const expected = pocPagination.total
    const visible = customPocs.value
    let allPocs = visible
    if (expected > visible.length) {
      const res = await getCustomPocList({ ...buildCustomPocFilterPayload(), page: 1, pageSize: expected })
      const data = res?.data ?? res
      allPocs = successfulResponse(res) && data.total === expected ? data.list : null
    }
    // The server can cap page size. Never substitute the visible page for a full archive.
    if (!Array.isArray(allPocs) || allPocs.length !== expected || visible !== customPocs.value) {
      feedback.error(t('poc.exportIncomplete'))
      return
    }
    
    // 创建ZIP文件
    const zip = new JSZip()
    const names = new Set()
    
    // 统计导出情况
    let exportedCount = 0
    let skippedCount = 0
    
    // 每个POC创建一个单独的文件
    for (const poc of allPocs) {
      // 跳过没有内容的POC
      if (!poc.content || poc.content.trim() === '') {
        skippedCount++
        continue
      }
      
      // 使用templateId作为文件名，清理非法字符
      const fileName = (poc.templateId || poc.name || 'poc')
        .replace(/[<>:"/\\|?*]/g, '-')
        .replace(/\s+/g, '-')
      const key = fileName.normalize('NFC').toLowerCase()
      if (names.has(key)) {
        feedback.error(t('poc.exportConflict'))
        return
      }
      names.add(key)
      zip.file(`${fileName}.yaml`, poc.content)
      exportedCount++
    }
    
    // 检查是否有有效的POC可导出
    if (exportedCount === 0) {
      feedback.warning(t('poc.noValidPocToExport'))
      return
    }
    
    // 生成ZIP并下载
    const content = await zip.generateAsync({ type: 'blob' })
    const dateStr = new Date().toISOString().slice(0, 10)
    saveAs(content, `custom-pocs-${dateStr}.zip`)
    
    // 显示导出结果
    if (skippedCount > 0) {
      feedback.warning(t('poc.exportedPocsWithSkipped', { exported: exportedCount, skipped: skippedCount }))
    } else {
      feedback.success(t('poc.exportedPocs', { count: exportedCount }))
    }
  } catch (e) {
    console.error('Export error:', e)
    feedback.error(t('poc.exportError'))
  } finally {
    exportPocLoading.value = false
  }
}

// 清空自定义POC（按当前筛选条件）
async function handleClearAllPocs() {
  if (customPocs.value.length === 0 && pocPagination.total === 0) {
    feedback.warning(t('poc.noPocToClear'))
    return
  }

  // 检查是否有筛选条件
  const hasFilter = customPocFilter.keyword || customPocFilter.severities.length || customPocFilter.protocols.length ||
    customPocFilter.products.length || customPocFilter.hasCve !== null || customPocFilter.tag || customPocFilter.enabled !== null

  // 构建提示信息
  let confirmMsg
  if (hasFilter) {
    const filterDesc = []
    if (customPocFilter.keyword) filterDesc.push(t('poc.filterNameContains', { name: customPocFilter.keyword }))
    if (customPocFilter.severities.length) filterDesc.push(t('poc.filterSeverityIs', { severity: customPocFilter.severities.join('/') }))
    if (customPocFilter.protocols.length) filterDesc.push(`${t('poc.filterProtocol')}: ${customPocFilter.protocols.join('/')}`)
    if (customPocFilter.products.length) filterDesc.push(`${t('poc.filterProduct')}: ${customPocFilter.products.join('/')}`)
    if (customPocFilter.hasCve === true) filterDesc.push(t('poc.cveYes'))
    if (customPocFilter.hasCve === false) filterDesc.push(t('poc.cveNo'))
    if (customPocFilter.tag) filterDesc.push(t('poc.filterTagContains', { tag: customPocFilter.tag }))
    if (customPocFilter.enabled === true) filterDesc.push(t('poc.filterStatusEnabled'))
    if (customPocFilter.enabled === false) filterDesc.push(t('poc.filterStatusDisabled'))
    confirmMsg = t('poc.confirmClearFilteredPoc', { filter: filterDesc.join('、'), count: pocPagination.total })
  } else {
    confirmMsg = t('poc.confirmClearPoc', { count: pocPagination.total })
  }

  try {
    await ElMessageBox.confirm(
      confirmMsg,
      t('poc.dangerOperation'),
      {
        type: 'warning',
        confirmButtonText: t('poc.confirmClearBtn'),
        cancelButtonText: t('poc.cancel'),
        confirmButtonClass: 'el-button--danger'
      }
    )

    clearPocLoading.value = true

    // 传递筛选条件（与列表筛选保持一致）
    const res = await clearAllCustomPoc(buildCustomPocFilterPayload())
    if (res.code === 0) {
      feedback.success(t('poc.clearedPocs', { count: res.deleted || pocPagination.total }))
      handlePocSearch()
    } else {
      feedback.error(res.msg || t('poc.clearFailed'))
    }
  } catch (e) {
    if (e !== 'cancel') {
      console.error('Clear error:', e)
      feedback.error(t('poc.clearFailed'))
    }
  } finally {
    clearPocLoading.value = false
  }
}

// ==================== 导入POC相关函数 ====================

// 显示导入对话框
function showImportPocDialog() {
  importPocEnabled.value = true
  resetImportPocDialog()
  importPocDialogVisible.value = true
}

// 处理ZIP文件选择
function handleImportPocZipChange(file) {
  if (file.raw.type !== 'application/zip' && !file.name.endsWith('.zip')) {
    feedback.error(t('poc.onlyZipAllowed'))
    importPocZipUploadRef.value?.clearFiles()
    importPocZipFile.value = null
    return
  }
  importPocZipFile.value = file.raw
}

function handleImportPocZipExceed() {
  feedback.warning(t('poc.onlyOneFile'))
}

// 重置导入对话框
function resetImportPocDialog() {
  importPocResult.value = null
  importPocZipFile.value = null
  importPocProgress.value = 0
  importPocStatus.value = ''
  importPocError.value = ''
  importPocLoading.value = false
  uploadedFileCount.value = 0
  if (importPocZipUploadRef.value) {
    importPocZipUploadRef.value.clearFiles()
  }
}

// 导入完成
function handleImportPocComplete() {
  importPocDialogVisible.value = false
}

// 上传ZIP包并解析导入
async function handleImportPocZip() {
  if (!importPocZipFile.value) return

  importPocLoading.value = true
  importPocStatus.value = 'extracting'
  importPocProgress.value = 10

  try {
    const zip = await JSZip.loadAsync(importPocZipFile.value)
    importPocProgress.value = 30

    // 查找所有yaml文件
    const filePromises = []

    zip.forEach((relativePath, zipEntry) => {
      if (!zipEntry.dir && (relativePath.endsWith('.yaml') || relativePath.endsWith('.yml'))) {
        // 跳过隐藏文件和特殊目录
        if (relativePath.includes('/.') || relativePath.startsWith('.')) return
        filePromises.push(zipEntry.async('string'))
      }
    })

    const yamlFiles = await Promise.all(filePromises)
    importPocProgress.value = 50
    uploadedFileCount.value = yamlFiles.length

    if (yamlFiles.length === 0) {
      importPocStatus.value = 'failed'
      importPocError.value = t('poc.noPocsInZip')
      importPocLoading.value = false
      return
    }

    // 解析并去重
    const pocsToImport = []
    const rejected = []
    const seenTemplateIds = new Set()
    const seenContents = new Set()

    for (const [offset, content] of yamlFiles.entries()) {
      const index = offset + 1
      try {
        const parsed = parseYamlToPreview(content)
        if (!parsed) {
          rejected.push({ index, key: 'documentNameMissing' })
          continue
        }
        const text = parsed.content.trim()
        if (seenTemplateIds.has(parsed.templateId) || seenContents.has(text)) {
          rejected.push({ index, key: 'duplicateDocument' })
          continue
        }
        seenTemplateIds.add(parsed.templateId)
        seenContents.add(text)
        pocsToImport.push({ index, doc: { ...parsed, enabled: importPocEnabled.value } })
      } catch {
        rejected.push({ index, key: 'invalidDocument' })
      }
    }

    importPocStatus.value = 'importing'
    importPocProgress.value = 60
    const result = await importCustomBatches(pocsToImport, rejected, batchImportCustomPoc, processed => {
      importPocProgress.value = 60 + Math.floor(processed / pocsToImport.length * 40)
    })
    importPocResult.value = result
    importPocStatus.value = result.status
    if (result.successCount || result.unknownCount) handlePocSearch()
  } catch {
    importPocStatus.value = 'failed'
    importPocError.value = t('poc.zipParseFailed')
  } finally {
    importPocLoading.value = false
  }
}

// 解析单个YAML文档为预览对象
function parseYamlToPreview(content) {
  const result = {
    templateId: '',
    name: '',
    author: '',
    severity: 'medium',
    description: '',
    tags: [],
    content: content
  }

  // 解析 id 字段
  const idMatch = content.match(/^id:\s*(.+)$/m)
  if (idMatch) {
    result.templateId = idMatch[1].trim()
  }

  // 解析 info 块中的字段
  const infoMatch = content.match(/info:\s*\n((?:\s+.+\n?)+)/m)
  if (infoMatch) {
    const infoBlock = infoMatch[1]

    // name
    const nameMatch = infoBlock.match(/^\s+name:\s*(.+)$/m)
    if (nameMatch) {
      result.name = nameMatch[1].trim()
    }

    // author
    const authorMatch = infoBlock.match(/^\s+author:\s*(.+)$/m)
    if (authorMatch) {
      result.author = authorMatch[1].trim()
    }

    // severity（已无 Unknown 级别，unknown 归一为 info）
    const severityMatch = infoBlock.match(/^\s+severity:\s*(.+)$/m)
    if (severityMatch) {
      const severity = severityMatch[1].trim().toLowerCase()
      if (['critical', 'high', 'medium', 'low', 'info'].includes(severity)) {
        result.severity = severity
      } else if (severity === 'unknown') {
        result.severity = 'info'
      }
    }

    // description (支持多行)
    const descMatch = infoBlock.match(/^\s+description:\s*\|?\s*\n?((?:\s{4,}.+\n?)*)/m)
    if (descMatch && descMatch[1]) {
      result.description = descMatch[1].trim()
    } else {
      const descSimpleMatch = infoBlock.match(/^\s+description:\s*(.+)$/m)
      if (descSimpleMatch) {
        result.description = descSimpleMatch[1].trim()
      }
    }

    // tags
    const tagsMatch = infoBlock.match(/^\s+tags:\s*(.+)$/m)
    if (tagsMatch) {
      const tagsStr = tagsMatch[1].trim()
      result.tags = tagsStr.split(',').map(t => t.trim()).filter(t => t)
    }
  }

  // 如果没有解析到必要字段，返回null
  if (!result.templateId && !result.name) {
    return null
  }

  // 如果没有name，使用templateId
  if (!result.name) {
    result.name = result.templateId
  }

  return result
}

// ==================== 导入POC相关函数结束 ====================

function getSeverityType(severity) {
  const map = {
    critical: 'danger',
    high: 'warning',
    medium: '',
    low: 'info',
    info: 'success'
  }
  return map[severity] || 'info'
}

const severityOrder = { critical: 0, high: 1, medium: 2, low: 3, info: 4 }
function sortBySeverity(a, b) {
  return (severityOrder[a.severity] ?? 99) - (severityOrder[b.severity] ?? 99)
}

function getNucleiTemplate() {
  return `id: custom-poc-template

info:
  name: Custom POC Template
  author: your-name
  severity: medium
  description: Description of the vulnerability
  tags: custom,poc

http:
  - method: GET
    path:
      - "{{BaseURL}}/vulnerable-path"

    matchers-condition: and
    matchers:
      - type: status
        status:
          - 200

      - type: word
        words:
          - "vulnerable-keyword"
        part: body
`
}

// 解析YAML内容，提取字段
function parseYamlContent() {
  const content = customPocForm.content
  if (!content) return

  // 解析 id 字段
  const idMatch = content.match(/^id:\s*(.+)$/m)
  if (idMatch) {
    customPocForm.templateId = idMatch[1].trim()
  }

  // 解析 info 块中的字段
  const infoMatch = content.match(/info:\s*\n((?:\s+.+\n?)+)/m)
  if (infoMatch) {
    const infoBlock = infoMatch[1]
    
    // name
    const nameMatch = infoBlock.match(/^\s+name:\s*(.+)$/m)
    if (nameMatch) {
      customPocForm.name = nameMatch[1].trim()
    }
    
    // author
    const authorMatch = infoBlock.match(/^\s+author:\s*(.+)$/m)
    if (authorMatch) {
      customPocForm.author = authorMatch[1].trim()
    }
    
    // severity（已无 Unknown 级别，unknown 归一为 info）
    const severityMatch = infoBlock.match(/^\s+severity:\s*(.+)$/m)
    if (severityMatch) {
      const severity = severityMatch[1].trim().toLowerCase()
      if (['critical', 'high', 'medium', 'low', 'info'].includes(severity)) {
        customPocForm.severity = severity
      } else if (severity === 'unknown') {
        customPocForm.severity = 'info'
      }
    }
    
    // description
    const descMatch = infoBlock.match(/^\s+description:\s*(.+)$/m)
    if (descMatch) {
      customPocForm.description = descMatch[1].trim()
    }
    
    // tags (可能是逗号分隔或YAML数组)
    const tagsMatch = infoBlock.match(/^\s+tags:\s*(.+)$/m)
    if (tagsMatch) {
      const tagsStr = tagsMatch[1].trim()
      // 处理逗号分隔的标签
      const tags = tagsStr.split(',').map(t => t.trim()).filter(t => t)
      customPocForm.tags = tags
      customPocForm.tagsInput = tags.join(', ') // 同步更新输入框
    }
  }
}

// 显示POC验证对话框
function showPocValidateDialog(row) {
  validatePoc.value = row
  pocValidateUrl.value = ''
  pocValidateResult.value = null
  pocValidateLogs.value = []
  currentTaskId = null
  pocValidateDialogVisible.value = true
}

// 显示扫描现有资产对话框
function showScanAssetsDialog(row) {
  scanAssetsPoc.value = row
  scanAssetsStarted.value = false
  scanAssetsLogs.value = []
  scanAssetsTaskIds = []
  scanAssetsProgress.total = 0
  scanAssetsProgress.completed = 0
  scanAssetsProgress.vulnCount = 0
  scanAssetsProgress.status = ''
  scanAssetsDialogVisible.value = true
}

// 清理扫描资产相关资源
function cleanupScanAssets() {
  if (scanAssetsPollTimer) {
    clearInterval(scanAssetsPollTimer)
    scanAssetsPollTimer = null
  }
  if (scanAssetsLogPollTimer) {
    clearInterval(scanAssetsLogPollTimer)
    scanAssetsLogPollTimer = null
  }
  scanAssetsTaskIds = []
}

// 对话框关闭时清理
function handleScanAssetsDialogClose() {
  cleanupScanAssets()
  scanAssetsLoading.value = false
}

// 开始监听扫描资产日志流
function startScanAssetsLogStream(taskIds) {
  // 关闭之前的连接
  if (scanAssetsLogPollTimer) {
    clearInterval(scanAssetsLogPollTimer)
  }

  scanAssetsTaskIds = taskIds
  scanAssetsLogLastCount = 0

  // Immediately fetch once
  fetchScanAssetsLogs()

  // Poll every 3 seconds
  scanAssetsLogPollTimer = setInterval(fetchScanAssetsLogs, 3000)
}

function restartScanAssetsLogs() {
  scanAssetsLogs.value = []
  scanAssetsLogLastCount = 0
  fetchScanAssetsLogs()
}

async function fetchScanAssetsLogs() {
  const ids = scanAssetsTaskIds
  if (ids.length === 0) return
  try {
    // Fetch logs for the first task (batch task)
    const res = await getTaskLogs({ taskId: scanAssetsTaskIds[0], limit: 500, includeDebug: scanAssetsIncludeDebug.value })
    if (ids !== scanAssetsTaskIds) return
    if (res.code === 0 && res.list) {
      const newLogs = res.list.slice(scanAssetsLogLastCount)
      scanAssetsLogLastCount = res.list.length
      for (const log of newLogs) {
        let displayMsg = log.message || ''
        // Check if log belongs to any of the current scan tasks
        const matchedTaskId = scanAssetsTaskIds.find(tid => displayMsg.includes(tid))
        if (matchedTaskId) {
          const taskIdPrefix = `[${matchedTaskId}] `
          if (displayMsg.startsWith(taskIdPrefix)) {
            displayMsg = displayMsg.substring(taskIdPrefix.length)
          }
          scanAssetsLogs.value.push({
            level: log.level || 'INFO',
            message: displayMsg,
            timestamp: log.timestamp || new Date().toLocaleTimeString()
          })
          if (scanAssetsLogs.value.length > 200) {
            scanAssetsLogs.value.shift()
          }
        }
      }
    }
  } catch (e) { /* ignore */ }
}

function pollValidationRecord(query, isCurrent, receive, expected, limit = 120, onPending) {
  let reading = false
  let ticks = 0
  const timer = setInterval(async () => {
    if (!isCurrent(timer)) return
    const timeout = ++ticks > limit
    if (reading && !timeout) return
    reading = true
    const reply = timeout ? { code: 0, status: 'TIMEOUT' }
      : await getPocValidationResult(query).catch(() => null)
    if (!isCurrent(timer)) return
    reading = false
    const receipt = validationReceipt(reply, expected)
    if (receipt) receive(receipt, reply)
    else onPending?.(reply)
  }, 2000)
  return timer
}

function finishScanAssets(receipt) {
  cleanupScanAssets()
  scanAssetsLoading.value = false
  scanAssetsProgress.vulnCount = receipt.rows.filter(row => row.matched).length
  scanAssetsProgress.completed = receipt.rows.length
  reportValidationProgress(scanAssetsProgress, scanAssetsLogs.value, receipt.reason, scanAssetsProgress.vulnCount)
}

function startScanAssetsPoll() {
  if (scanAssetsPollTimer) clearInterval(scanAssetsPollTimer)
  const [taskId] = scanAssetsTaskIds
  if (!scanAssetsTaskIds.length && scanAssetsProgress.total === 0) {
    return finishScanAssets({ reason: 'asset.noValidTargets', rows: [] })
  }
  if (!taskId || scanAssetsTaskIds.length !== 1) return finishScanAssets(validationReceipt(null))
  scanAssetsPollTimer = pollValidationRecord({ taskId }, timer => timer === scanAssetsPollTimer,
    finishScanAssets, scanAssetsProgress.total)
}

// 执行扫描现有资产
async function handleScanAssets() {
  // 清理之前的资源
  cleanupScanAssets()
  const session = scanAssetsTaskIds
  
  scanAssetsLoading.value = true
  scanAssetsStarted.value = true
  scanAssetsLogs.value = []
  scanAssetsProgress.total = 0
  scanAssetsProgress.completed = 0
  scanAssetsProgress.vulnCount = 0
  scanAssetsProgress.status = ''

  // 添加初始日志
  scanAssetsLogs.value.push({
    level: 'INFO',
    message: '正在提交扫描任务...',
    timestamp: new Date().toLocaleTimeString()
  })

  try {
    const res = await scanAssetsWithPoc({
      pocId: scanAssetsPoc.value.id
    })

    if (session !== scanAssetsTaskIds) return
    if (res.code === 0 && res.data === undefined && res.totalScanned === 0 &&
        Array.isArray(res.taskIds) && !res.taskIds.length) {
      startScanAssetsPoll()
    } else if (res.code === 0 && res.data === undefined && Number.isSafeInteger(res.totalScanned) && res.totalScanned > 0) {
      scanAssetsProgress.total = res.totalScanned
      
      scanAssetsLogs.value.push({
        level: 'INFO',
        message: `已创建批量扫描任务，目标: ${res.totalScanned} 个资产`,
        timestamp: new Date().toLocaleTimeString()
      })
      
      if (Array.isArray(res.taskIds) && res.taskIds.length === 1 && typeof res.taskIds[0] === 'string' && res.taskIds[0].trim()) {
        // 开始监听日志流
        startScanAssetsLogStream(res.taskIds)
        // 开始轮询任务状态
        startScanAssetsPoll()
      } else {
        finishScanAssets(validationReceipt(null))
      }
    } else {
      finishScanAssets(validationReceipt(null))
    }
  } catch {
    if (session === scanAssetsTaskIds) finishScanAssets(validationReceipt(null))
  }
}

// 轮询定时器
let pollTimer = null

// 清理轮询定时器和日志流
onUnmounted(() => {
  cleanupValidation()
  cleanupScanAssets()
  cleanupBatchValidation()
  // 清理全局批量验证轮询
  if (globalBatchPollTimer) {
    clearInterval(globalBatchPollTimer)
    globalBatchPollTimer = null
  }
})

// 清理验证相关资源
function cleanupValidation() {
  if (pollTimer) {
    clearInterval(pollTimer)
    pollTimer = null
  }
  if (logPollTimer) {
    clearInterval(logPollTimer)
    logPollTimer = null
  }
  currentTaskId = null
}

// 对话框关闭时清理
function handleValidateDialogClose() {
  cleanupValidation()
  pocValidateLoading.value = false
}

// 开始监听日志流
function startLogStream(taskId) {
  if (logPollTimer) {
    clearInterval(logPollTimer)
  }
  pocValidateLogs.value = []
  currentTaskId = taskId
  logPollLastCount = 0

  // Immediately fetch once
  fetchValidationLogs(taskId)

  // Poll every 3 seconds
  logPollTimer = setInterval(() => fetchValidationLogs(taskId), 3000)
}

function restartValidationLogs() {
  if (!currentTaskId) return
  pocValidateLogs.value = []
  logPollLastCount = 0
  fetchValidationLogs(currentTaskId)
}

async function fetchValidationLogs(taskId) {
  try {
    const res = await getTaskLogs({ taskId, limit: 200, includeDebug: pocValidateIncludeDebug.value })
    if (res.code === 0 && res.list) {
      const newLogs = res.list.slice(logPollLastCount)
      logPollLastCount = res.list.length
      for (const log of newLogs) {
        let displayMsg = log.message || ''
        const taskIdPrefix = `[${taskId}] `
        if (displayMsg.startsWith(taskIdPrefix)) {
          displayMsg = displayMsg.substring(taskIdPrefix.length)
        }
        pocValidateLogs.value.push({
          level: log.level || 'INFO',
          message: displayMsg,
          timestamp: log.timestamp || new Date().toLocaleTimeString()
        })
      }
      if (pocValidateLogs.value.length > 50) {
        pocValidateLogs.value = pocValidateLogs.value.slice(-50)
      }
    }
  } catch (e) { /* ignore */ }
}

// 执行POC验证
async function handleValidatePoc() {
  if (!pocValidateUrl.value) {
    feedback.warning(t('poc.pleaseEnterTargetUrl'))
    return
  }

  pocValidateLoading.value = true
  pocValidateResult.value = null
  pocValidateLogs.value = []

  // 清理之前的轮询和日志流
  cleanupValidation()

  // 添加初始日志
  pocValidateLogs.value.push({
    level: 'INFO',
    message: '正在提交验证任务...',
    timestamp: new Date().toLocaleTimeString()
  })

  try {
    const res = await validatePocApi({
      id: validatePoc.value.id,
      url: pocValidateUrl.value,
      pocType: validatePoc.value.pocType || 'custom'
    })

    if (res.code === 0) {
      pocValidateLogs.value.push({
        level: 'INFO',
        message: `任务已下发，TaskId: ${res.taskId}`,
        timestamp: new Date().toLocaleTimeString()
      })

      // 如果返回了taskId，开始监听日志和轮询结果
      if (res.taskId) {
        startLogStream(res.taskId)
        startPollingResult(res.taskId)
      }
    } else {
      pocValidateLogs.value.push({
        level: 'ERROR',
        message: res.msg || '验证失败',
        timestamp: new Date().toLocaleTimeString()
      })
      feedback.error(t('poc.validateFailed'))
      pocValidateLoading.value = false
    }
  } catch (e) {
    pocValidateLogs.value.push({
      level: 'ERROR',
      message: '验证请求失败: ' + e.message,
      timestamp: new Date().toLocaleTimeString()
    })
    feedback.error(t('feedback.validationRequest'))
    pocValidateLoading.value = false
  }
}

// 开始轮询查询结果
function startPollingResult(taskId) {
  if (pollTimer) clearInterval(pollTimer)
  pollTimer = pollValidationRecord({ taskId }, timer => timer === pollTimer, receipt => {
    cleanupValidation()
    pocValidateLoading.value = false
    const timestamp = new Date().toLocaleTimeString()
    if (receipt.reason) {
      const message = t(receipt.reason)
      pocValidateResult.value = receipt
      pocValidateLogs.value.push({ level: 'ERROR', message, timestamp })
      if (receipt.status === 'PARTIAL') feedback.warning(message)
      else feedback.error(message)
      return
    }
    const [result] = receipt.rows
    const message = result.matched ? t('poc.vulnFoundAt', { url: result.matchedUrl }) : t('poc.validateCompleteNoVuln')
    pocValidateLogs.value.push({ level: 'INFO', message, timestamp })
    pocValidateResult.value = {
      matched: result.matched,
      severity: result.severity || validatePoc.value.severity,
      details: [result.matchedUrl, result.details, result.matched && result.output].filter(Boolean).join('\n'),
      status: receipt.status
    }
    if (result.matched) feedback.warning(message)
    else feedback.info(message)
  }, 1, 60)
}

// 默认模板选择变化
function handleTemplateSelectionChange(selection) {
  selectedTemplates.value = selection
}

// 显示单个默认模板验证对话框
function showTemplateValidateDialog(row) {
  validatePoc.value = {
    id: row._id || row.id,
    name: row.name,
    templateId: row.id,
    severity: row.severity,
    pocType: 'nuclei'  // 标记为nuclei默认模板
  }
  pocValidateUrl.value = ''
  pocValidateResult.value = null
  pocValidateLogs.value = []
  currentTaskId = null
  pocValidateDialogVisible.value = true
}

// 显示默认模板批量验证对话框
function showTemplateBatchValidateDialog() {
  if (selectedTemplates.value.length === 0) {
    feedback.warning(t('poc.pleaseSelectTemplates'))
    return
  }
  templateBatchValidateUrls.value = ''
  batchTargetInputType.value = 'text'
  templateBatchValidateLogs.value = []
  templateBatchValidateResults.value = []
  templateBatchValidateProgress.total = 0
  templateBatchValidateProgress.completed = 0
  templateBatchValidateProgress.status = ''
  currentBatchId = null
  templateBatchValidateDialogVisible.value = true
}

// 处理批量URL文件上传
function handleBatchUrlFileChange(file) {
  const reader = new FileReader()
  reader.onload = (e) => {
    templateBatchValidateUrls.value = e.target.result
  }
  reader.readAsText(file.raw)
}

// 处理批量URL文件移除
function handleBatchUrlFileRemove() {
  templateBatchValidateUrls.value = ''
}

// 导出验证结果
function handleExportResults(command) {
  let dataToExport = templateBatchValidateResults.value
  
  if (command === 'matched') {
    dataToExport = dataToExport.filter(r => r.matched)
  }
  
  if (dataToExport.length === 0) {
    feedback.warning(t('poc.noDataToExport'))
    return
  }
  
  const timestamp = new Date().toISOString().slice(0, 19).replace(/[:-]/g, '')
  
  if (command === 'csv') {
    // 导出CSV格式
    const headers = ['模板名称', '模板ID', '级别', '结果', '匹配URL', '详情']
    const rows = dataToExport.map(r => [
      r.pocName || '',
      r.templateId || r.pocId || '',
      r.severity || '',
      r.matched ? '匹配' : '未匹配',
      r.matchedUrl || '',
      (r.details || '').replace(/[\n\r]/g, ' ')
    ])
    
    const csvContent = [headers, ...rows]
      .map(row => row.map(cell => `"${cell}"`).join(','))
      .join('\n')
    
    const blob = new Blob(['\ufeff' + csvContent], { type: 'text/csv;charset=utf-8' })
    downloadFile(blob, `poc_validation_results_${timestamp}.csv`)
  } else {
    // 导出JSON格式
    const jsonContent = JSON.stringify(dataToExport, null, 2)
    const blob = new Blob([jsonContent], { type: 'application/json' })
    downloadFile(blob, `poc_validation_results_${timestamp}.json`)
  }
  
  feedback.success(t('poc.exportSuccess'))
}

// 下载文件
function downloadFile(blob, filename) {
  const url = URL.createObjectURL(blob)
  const link = document.createElement('a')
  link.href = url
  link.download = filename
  document.body.appendChild(link)
  link.click()
  document.body.removeChild(link)
  URL.revokeObjectURL(url)
}

// 清理批量验证资源
function cleanupBatchValidation() {
  if (batchPollTimer) {
    clearInterval(batchPollTimer)
    batchPollTimer = null
  }
  if (batchLogPollTimer) {
    clearInterval(batchLogPollTimer)
    batchLogPollTimer = null
  }
  currentBatchId = null
  currentBatchTaskIds.value = []
}

// 批量验证对话框关闭
function handleBatchValidateDialogClose() {
  cleanupBatchValidation()
  templateBatchValidateLoading.value = false
}

// 开始批量验证日志流
function startBatchLogStream(batchId) {
  if (batchLogPollTimer) {
    clearInterval(batchLogPollTimer)
  }
  currentBatchId = batchId
  batchLogLastCount = 0

  // Immediately fetch once
  fetchBatchLogs()

  // Poll every 3 seconds
  batchLogPollTimer = setInterval(fetchBatchLogs, 3000)
}

function restartBatchLogs() {
  templateBatchValidateLogs.value = []
  batchLogLastCount = 0
  fetchBatchLogs()
}

async function fetchBatchLogs() {
  const ids = currentBatchTaskIds.value
  if (ids.length === 0) return
  try {
    // Fetch logs for each task in the batch
    for (const taskId of ids) {
      const res = await getTaskLogs({ taskId, limit: 500, includeDebug: batchValidateIncludeDebug.value })
      if (ids !== currentBatchTaskIds.value) return
      if (res.code === 0 && res.list) {
        const newLogs = res.list.slice(batchLogLastCount)
        batchLogLastCount = res.list.length
        for (const log of newLogs) {
          let displayMsg = log.message || ''
          const taskIdMatch = displayMsg.match(/^\[poc-validate-\d+\]\s*/)
          if (taskIdMatch) {
            displayMsg = displayMsg.substring(taskIdMatch[0].length)
          }
          templateBatchValidateLogs.value.push({
            level: log.level || 'INFO',
            message: displayMsg,
            timestamp: log.timestamp || new Date().toLocaleTimeString()
          })
          if (templateBatchValidateLogs.value.length > 100) {
            templateBatchValidateLogs.value.shift()
          }
        }
      }
    }
  } catch (e) { /* ignore */ }
}

// 执行默认模板批量验证
async function handleTemplateBatchValidate() {
  const urls = batchTargetUrls.value
  if (urls.length === 0) {
    feedback.warning(t('feedback.validUrl'))
    return
  }
  
  if (selectedTemplates.value.length === 0) {
    feedback.warning(t('poc.pleaseSelectTemplates'))
    return
  }

  templateBatchValidateLoading.value = true
  templateBatchValidateLogs.value = []
  templateBatchValidateResults.value = []
  
  // 总任务数 = 模板数 × URL数
  const totalTasks = selectedTemplates.value.length * urls.length
  templateBatchValidateProgress.total = totalTasks
  templateBatchValidateProgress.completed = 0
  templateBatchValidateProgress.status = ''
  
  cleanupBatchValidation()

  templateBatchValidateLogs.value.push({
    level: 'INFO',
    message: `正在提交批量验证任务，${selectedTemplates.value.length} 个模板 × ${urls.length} 个目标 = ${totalTasks} 个任务...`,
    timestamp: new Date().toLocaleTimeString()
  })

  // 为每个模板和URL组合创建验证任务
  const taskIds = []
  const batchId = `batch-${Date.now()}`
  currentBatchId = batchId
  currentBatchTaskIds.value = [] // 清空之前的任务ID

  for (const url of urls) {
    for (const tpl of selectedTemplates.value) {
      try {
        const res = await validatePocApi({
          id: tpl._id || tpl.id,
          url: url,
          pocType: 'nuclei'
        })

        if (res.code === 0 && res.taskId) {
          taskIds.push(res.taskId)
        } else {
          templateBatchValidateLogs.value.push({
            level: 'ERROR',
            message: t('poc.validateFailed'),
            timestamp: new Date().toLocaleTimeString()
          })
        }
      } catch (e) {
        templateBatchValidateLogs.value.push({
          level: 'ERROR',
          message: t('poc.validationUnknown'),
          timestamp: new Date().toLocaleTimeString()
        })
      }
    }
  }

  if (batchId !== currentBatchId) return
  if (taskIds.length > 0) {
    // 保存任务ID列表并启动日志流
    currentBatchTaskIds.value = taskIds
    startBatchLogStream(batchId)
    
    templateBatchValidateLogs.value.push({
      level: 'INFO',
      message: `共下发 ${taskIds.length} 个任务，开始轮询结果...`,
      timestamp: new Date().toLocaleTimeString()
    })
    startBatchPolling(batchId, taskIds)
  } else {
    finishTemplateBatch('poc.validateFailed')
  }
}

function validationPercentage({ total, completed, status }) {
  if (status === 'success') return 100
  return total > 0 ? Math.min(99, Math.floor(completed / total * 100)) : 0
}

function reportValidationProgress(progress, logs, reason, matches) {
  const partial = reason && (progress.completed > 0 || reason === 'task.partial')
  progress.status = reason ? (partial ? 'warning' : 'exception') : 'success'
  const message = reason
    ? (partial && reason !== 'task.partial' ? t('task.partial') + ' · ' : '') + t(reason)
    : matches ? t('poc.foundVulns') + ' ' + matches : t('poc.validateCompleteNoVuln')
  logs.push({ level: reason ? 'ERROR' : 'INFO', message, timestamp: new Date().toLocaleTimeString() })
  if (partial || (!reason && matches)) feedback.warning(message)
  else if (reason) feedback.error(message)
  else feedback.info(message)
}

function finishTemplateBatch(reason) {
  cleanupBatchValidation()
  templateBatchValidateLoading.value = false
  const rows = templateBatchValidateResults.value
  reportValidationProgress(templateBatchValidateProgress, templateBatchValidateLogs.value,
    reason, rows.filter(row => row.matched).length)
}

// 批量验证轮询
function startBatchPolling(batchId, taskIds) {
  if (batchPollTimer) clearInterval(batchPollTimer)
  currentBatchId = batchId
  let pollCount = 0
  let reading = false
  const pending = new Set(taskIds.filter(id => typeof id === 'string' && id.trim()))
  const progress = templateBatchValidateProgress
  let reason = pending.size === progress.total && taskIds.length === pending.size ? '' : 'poc.validationUnknown'
  const timer = setInterval(async () => {
    if (++pollCount > 120) return finishTemplateBatch('poc.validateTimeout')
    if (reading) return
    reading = true
    for (const taskId of pending) {
      const reply = await getPocValidationResult({ taskId }).catch(() => null)
      if (batchPollTimer !== timer || currentBatchId !== batchId) return
      const receipt = validationReceipt(reply, 1)
      if (!receipt) continue
      pending.delete(taskId)
      if (!receipt.reason) progress.completed++
      else reason ||= receipt.reason
      for (const row of receipt.rows) templateBatchValidateResults.value.push(row)
    }
    reading = false
    if (!pending.size) finishTemplateBatch(reason)
  }, 2000)
  batchPollTimer = timer
}

// ==================== 全局批量验证（Tab右侧按钮） ====================

function showGlobalBatchValidateDialog() {
  if (persistentTask.value && persistentTask.value.status === 'running') {
    feedback.warning(t('feedback.batchRunning'))
    return
  }
  globalBatchScope.value = 'all'
  globalBatchValidateUrls.value = ''
  globalBatchTargetInputType.value = 'text'
  globalBatchValidateLoading.value = false
  globalBatchValidateDialogVisible.value = true
}

function saveGlobalBatchTaskToStorage() {
  if (!persistentTask.value) return
  batchCache.set(JSON.stringify({ ...persistentTask.value, savedAt: Date.now() }))
}

function applyGlobalReceipt(receipt, total) {
  const task = persistentTask.value
  const { rows } = receipt
  // 一个目标允许多条结果。记录数少于目标数时无法确认完整性。
  if (!receipt.reason && (!task.urlCount || rows.length < task.urlCount)) {
    receipt = { ...receipt, status: 'PARTIAL', reason: 'task.partial' }
  }
  Object.assign(task, {
    status: !receipt.reason ? 'completed' : receipt.status === 'PARTIAL' ? 'partial' : 'failed',
    receiptStatus: receipt.status,
    reason: receipt.reason,
    total: Math.max(task.urlCount, rows.length, Number.isSafeInteger(total) ? total : 0),
    completed: rows.length,
    matched: rows.filter(row => row.matched).length,
    results: rows
  })
}

// 恢复常驻任务
function restorePersistentTask() {
  const saved = batchCache.get()
  if (!saved) return
  try {
    const info = JSON.parse(saved)
    const age = Date.now() - info.savedAt
    if (typeof info.batchId === 'string' && info.batchId.trim() && age >= 0 && age < 2 * 60 * 60 * 1000) {
      const urlCount = Number.isSafeInteger(info.urlCount) && info.urlCount > 0 ? info.urlCount
        : new Set((info.urls || '').split('\n').map(u => u.trim()).filter(Boolean)).size
      persistentTask.value = {
        batchId: info.batchId,
        scope: info.scope,
        status: 'running',
        total: urlCount,
        completed: 0,
        urlCount
      }

      if (info.status === 'running' && !info.receiptStatus) {
        globalBatchValidateLoading.value = true
        startGlobalBatchPolling(info.batchId)
      } else {
        // 旧缓存将所有终态存成 completed，只保留可核实的行。
        const status = info.receiptStatus === 'SUCCESS' && info.status !== 'completed'
          ? 'PARTIAL' : info.receiptStatus || 'PARTIAL'
        const receipt = validationReceipt({ code: 0, status, results: info.results,
          totalCount: info.total, completedCount: info.completed })
        applyGlobalReceipt(receipt || validationReceipt(null), info.total)
      }
    } else {
      batchCache.remove()
    }
  } catch (e) {
    batchCache.remove()
  }
}

function dismissPersistentTask() {
  persistentTask.value = null
  globalBatchResultDialogVisible.value = false
  batchCache.remove()
  if (globalBatchPollTimer) {
    clearInterval(globalBatchPollTimer)
    globalBatchPollTimer = null
  }
  globalBatchValidateLoading.value = false
}

function showGlobalBatchResultDialog() {
  globalBatchResultDialogVisible.value = true
}

function getPocScopeTagType(scope) {
  switch (scope) {
    case 'template': return 'primary'
    case 'custom': return 'warning'
    default: return 'info'
  }
}
function getPocScopeLabel(scope) {
  switch (scope) {
    case 'template': return '默认模板'
    case 'custom': return '自定义POC'
    default: return '全部POC'
  }
}

function handleGlobalBatchUrlFileChange(file) {
  const reader = new FileReader()
  reader.onload = (e) => {
    globalBatchValidateUrls.value = e.target.result
  }
  reader.readAsText(file.raw)
}

function handleGlobalBatchUrlFileRemove() {
  globalBatchValidateUrls.value = ''
}

async function handleGlobalBatchValidate() {
  const urls = globalBatchTargetUrls.value
  if (urls.length === 0) {
    feedback.warning(t('feedback.validUrl'))
    return
  }

  globalBatchValidateLoading.value = true

  const scope = globalBatchScope.value
  const useTemplate = scope === 'all' || scope === 'template'
  const useCustom = scope === 'all' || scope === 'custom'

  try {
    const res = await batchValidatePoc({
      urls: urls,
      useTemplate: useTemplate,
      useCustom: useCustom,
      timeout: 30,
      concurrency: 10
    })

    if (res.code === 0 && res.batchId) {
      // 初始化常驻任务
      persistentTask.value = {
        batchId: res.batchId,
        scope: scope,
        status: 'running',
        total: urls.length,
        completed: 0,
        matched: 0,
        urlCount: urls.length
      }

      saveGlobalBatchTaskToStorage()
      startGlobalBatchPolling(res.batchId)

      // 关闭弹窗
      globalBatchValidateDialogVisible.value = false
      feedback.success(t('feedback.batchSent'))
    } else {
      globalBatchValidateLoading.value = false
      feedback.error(t('poc.taskSubmitFailed'))
    }
  } catch (e) {
    globalBatchValidateLoading.value = false
    feedback.error(t('feedback.validationRequest'))
  }
}

function startGlobalBatchPolling(batchId) {
  if (globalBatchPollTimer) clearInterval(globalBatchPollTimer)
  const current = timer => {
    if (timer !== globalBatchPollTimer) return false
    if (!batchCache.isCurrent() || persistentTask.value?.batchId !== batchId) {
      clearInterval(timer)
      globalBatchPollTimer = null
      return false
    }
    return true
  }
  globalBatchPollTimer = pollValidationRecord({ batchId }, current, (receipt, reply) => {
    clearInterval(globalBatchPollTimer)
    globalBatchPollTimer = null
    globalBatchValidateLoading.value = false
    applyGlobalReceipt(receipt, reply?.totalCount)
    saveGlobalBatchTaskToStorage()
    const { status, reason, matched } = persistentTask.value
    if (status === 'partial') feedback.warning(t(reason))
    else if (reason) feedback.error(t(reason))
    else if (matched) feedback.warning(t('poc.foundVulns') + ' ' + matched)
    else feedback.info(t('poc.validateCompleteNoVuln'))
  }, undefined, 120, ({ totalCount, completedCount }) => {
    if (Number.isSafeInteger(totalCount) && totalCount > 0 && Number.isSafeInteger(completedCount) &&
        completedCount >= 0 && completedCount <= totalCount) {
      persistentTask.value.total = totalCount
      persistentTask.value.completed = completedCount
    }
  })
}

function handleGlobalExportResults(command) {
  let dataToExport = globalBatchValidateResults.value
  if (command === 'matched') {
    dataToExport = dataToExport.filter(r => r.matched)
  }
  if (dataToExport.length === 0) {
    feedback.warning(t('poc.noDataToExport'))
    return
  }

  const timestamp = new Date().toISOString().slice(0, 19).replace(/[:-]/g, '')

  if (command === 'csv') {
    const headers = ['POC名称', '模板ID', '级别', '结果', '匹配URL', '详情']
    const rows = dataToExport.map(r => [
      r.pocName || '',
      r.templateId || r.pocId || '',
      r.severity || '',
      r.matched ? '匹配' : '未匹配',
      r.matchedUrl || '',
      (r.details || '').replace(/[\n\r]/g, ' ')
    ])
    const csvContent = [headers, ...rows]
      .map(row => row.map(cell => `"${cell}"`).join(','))
      .join('\n')
    const blob = new Blob(['\ufeff' + csvContent], { type: 'text/csv;charset=utf-8' })
    downloadFile(blob, `poc_validation_results_${timestamp}.csv`)
  } else {
    const jsonContent = JSON.stringify(dataToExport, null, 2)
    const blob = new Blob([jsonContent], { type: 'application/json' })
    downloadFile(blob, `poc_validation_results_${timestamp}.json`)
  }
  feedback.success(t('poc.exportSuccess'))
}

// 显示AI辅助对话框
function showAiAssistDialog() {
  aiAssistForm.description = ''
  aiAssistForm.vulnType = ''
  aiAssistForm.cveId = ''
  aiAssistForm.reference = ''
  aiAssistDialogVisible.value = true
}

// 使用AI生成POC
async function generatePocWithAi() {
  if (aiGenerating.value || !aiAssistDialogVisible.value || !customPocDialogVisible.value || !batchCache.isCurrent()) return
  if (!aiAssistForm.description && !aiAssistForm.cveId) {
    feedback.warning(t('poc.pleaseEnterVulnDesc'))
    return
  }

  if (!aiConfig.value.baseUrl) {
    feedback.warning(t('aiConfig.pleaseConfigBaseUrl'))
    return
  }

  const revision = ++editorRevision
  const current = () => revision === editorRevision && batchCache.isCurrent()
  aiGenerating.value = true
  try {
    const reply = await chat({ config: aiConfig.value, prompt: buildPocPrompt() })
    if (!current()) return
    const content = extractYamlBlock(reply)

    if (!content || !content.includes('id:')) {
      throw new Error('AI返回的内容不是有效的Nuclei POC格式')
    }

    // 保存到缓存（关闭对话框后仍可恢复）
    aiGeneratedPocCache.value = content
    // 将生成的POC填入编辑框
    customPocForm.content = content
    // 自动解析YAML
    parseYamlContent()
    aiAssistDialogVisible.value = false
    feedback.success(t('poc.pocGenerateSuccess'))
  } catch (e) {
    if (!current()) return
    console.error('AI生成POC失败:', e)
    if (e.code === 'NETWORK') {
      feedback.error(t('aiConfig.connectionFailed'))
    } else {
      feedback.error(t('poc.aiGenerateFailed'))
    }
  } finally {
    if (revision === editorRevision) aiGenerating.value = false
  }
}

// 构建POC生成提示词
function buildPocPrompt() {
  const vulnTypeMap = {
    'sqli': 'SQL注入',
    'xss': 'XSS跨站脚本',
    'rce': '命令注入/远程代码执行',
    'lfi': '文件包含/文件读取',
    'ssrf': 'SSRF服务端请求伪造',
    'unauth': '未授权访问',
    'info-disclosure': '信息泄露',
    'cve': 'CVE漏洞',
    'other': '其他'
  }
  
  let prompt = `你是一个专业的安全研究员，擅长编写Nuclei漏洞检测模板。请根据以下信息生成一个Nuclei YAML格式的POC模板。

要求：
1. 生成标准的Nuclei YAML模板格式
2. 包含完整的id、info、http/tcp等部分
3. 使用合适的匹配器(matchers)来检测漏洞
4. 添加适当的标签(tags)
5. 只输出YAML代码，不要其他解释

`

  if (aiAssistForm.cveId) {
    prompt += `CVE编号: ${aiAssistForm.cveId}\n`
  }
  
  if (aiAssistForm.vulnType) {
    prompt += `漏洞类型: ${vulnTypeMap[aiAssistForm.vulnType] || aiAssistForm.vulnType}\n`
  }
  
  if (aiAssistForm.description) {
    prompt += `漏洞描述: ${aiAssistForm.description}\n`
  }
  
  if (aiAssistForm.reference) {
    prompt += `参考信息: ${aiAssistForm.reference}\n`
  }
  
  prompt += `
请生成Nuclei POC模板：`

  return prompt
}

// ==================== 目录扫描字典相关方法 ====================

// 加载目录扫描字典列表
function loadDirscanDicts() {
  return dirscanDictRead(() => getDirScanDictList({
    page: dirscanDictPagination.page,
    pageSize: dirscanDictPagination.pageSize
  }))
}

// 显示字典编辑表单
function showDirscanDictForm(row = null) {
  if (row) {
    Object.assign(dirscanDictForm, {
      id: row.id,
      name: row.name,
      description: row.description || '',
      content: row.content || '',
      enabled: row.enabled
    })
  } else {
    Object.assign(dirscanDictForm, {
      id: '',
      name: '',
      description: '',
      content: '',
      enabled: true
    })
  }
  dirscanDictDialogVisible.value = true
}

// Lock before asynchronous validation. Keep the submitted draft separate from later edits.
const pendingDictionaries = reactive(new Set())
async function saveDictionary(form, validator, dialog, save, refresh) {
  if (pendingDictionaries.has(form)) return
  const record = { ...form, id: form.id || undefined }
  if (!record.name?.trim() || !record.content?.trim()) {
    feedback.warning(t(!record.name?.trim() ? 'poc.dictNamePlaceholder' : 'poc.dictContentRequired'), 'dictionary-save')
    return
  }
  pendingDictionaries.add(form)
  try {
    try {
      if (!await validator.value.validate()) return
    } catch {
      return
    }
    const unchanged = () => Object.keys(record).every(key =>
      record[key] === (key === 'id' ? form.id || undefined : form[key]))
    if (!unchanged()) return
    const res = await save(record)
    if (!successfulResponse(res)) {
      feedback.error(t('poc.saveFailed'), 'dictionary-save')
      return
    }
    feedback.success(record.id ? t('common.updateSuccess') : t('common.createSuccess'), 'dictionary-save')
    if (unchanged()) dialog.value = false
    refresh()
  } catch {
    feedback.error(t('poc.saveFailed'), 'dictionary-save')
  } finally {
    pendingDictionaries.delete(form)
  }
}

function handleSaveDirscanDict() {
  return saveDictionary(dirscanDictForm, dirscanDictFormRef, dirscanDictDialogVisible, saveDirScanDict, loadDirscanDicts)
}

// 删除目录扫描字典
async function handleDeleteDirscanDict(row) {
  if (row.isBuiltin !== false) return
  try {
    await ElMessageBox.confirm(`确定要删除字典 "${row.name}" 吗？`, '确认删除', {
      type: 'warning'
    })
    if (row.isBuiltin !== false || !dirscanDicts.value.includes(row)) return
    const res = await deleteDirScanDict({ id: row.id })
    if (res.code === 0) {
      feedback.success(t('poc.deleteSuccess'))
      loadDirscanDicts()
    } else {
      feedback.error(t('poc.deleteFailed'))
    }
  } catch (e) {
    if (e !== 'cancel') {
      console.error('删除字典失败:', e)
    }
  }
}

// 清空自定义目录扫描字典
async function handleClearDirscanDict() {
  try {
    await ElMessageBox.confirm('确定要清空所有自定义字典吗？内置字典不会被删除。', '确认清空', {
      type: 'warning'
    })
    clearDictLoading.value = true
    const res = await clearDirScanDict()
    if (res.code === 0) {
      feedback.success(t('poc.clearedDicts', { count: res.deleted }))
      loadDirscanDicts()
    } else {
      feedback.error(t('poc.clearFailed'))
    }
  } catch (e) {
    if (e !== 'cancel') {
      console.error('清空字典失败:', e)
    }
  } finally {
    clearDictLoading.value = false
  }
}

// 计算字典路径数量
function countDictPaths(content) {
  if (!content) return 0
  const lines = content.split('\n')
  let count = 0
  for (const line of lines) {
    const trimmed = line.trim()
    if (trimmed && !trimmed.startsWith('#')) {
      count++
    }
  }
  return count
}

// ==================== 子域名字典相关方法 ====================

// 加载子域名字典列表
function loadSubdomainDicts() {
  return subdomainDictRead(() => getSubdomainDictList({
    page: subdomainDictPagination.page,
    pageSize: subdomainDictPagination.pageSize
  }))
}

// 显示子域名字典编辑表单
function showSubdomainDictForm(row = null) {
  if (row) {
    Object.assign(subdomainDictForm, {
      id: row.id,
      name: row.name,
      description: row.description || '',
      content: row.content || '',
      enabled: row.enabled
    })
  } else {
    Object.assign(subdomainDictForm, {
      id: '',
      name: '',
      description: '',
      content: '',
      enabled: true
    })
  }
  subdomainDictDialogVisible.value = true
}

// 保存子域名字典
function handleSaveSubdomainDict() {
  return saveDictionary(subdomainDictForm, subdomainDictFormRef, subdomainDictDialogVisible, saveSubdomainDict, loadSubdomainDicts)
}

// 删除子域名字典
async function handleDeleteSubdomainDict(row) {
  if (row.isBuiltin !== false) return
  try {
    await ElMessageBox.confirm(`确定要删除字典 "${row.name}" 吗？`, '确认删除', {
      type: 'warning'
    })
    if (row.isBuiltin !== false || !subdomainDicts.value.includes(row)) return
    const res = await deleteSubdomainDict({ id: row.id })
    if (res.code === 0) {
      feedback.success(t('poc.deleteSuccess'))
      loadSubdomainDicts()
    } else {
      feedback.error(t('poc.deleteFailed'))
    }
  } catch (e) {
    if (e !== 'cancel') {
      console.error('删除子域名字典失败:', e)
    }
  }
}

// 清空自定义子域名字典
async function handleClearSubdomainDict() {
  try {
    await ElMessageBox.confirm('确定要清空所有自定义字典吗？内置字典不会被删除。', '确认清空', {
      type: 'warning'
    })
    clearSubdomainDictLoading.value = true
    const res = await clearSubdomainDict()
    if (res.code === 0) {
      feedback.success(t('poc.clearedDicts', { count: res.deleted }))
      loadSubdomainDicts()
    } else {
      feedback.error(t('poc.clearFailed'))
    }
  } catch (e) {
    if (e !== 'cancel') {
      console.error('清空子域名字典失败:', e)
    }
  } finally {
    clearSubdomainDictLoading.value = false
  }
}

// 计算子域名词条数量
function countSubdomainWords(content) {
  if (!content) return 0
  const lines = content.split('\n')
  let count = 0
  for (const line of lines) {
    const trimmed = line.trim()
    if (trimmed && !trimmed.startsWith('#')) {
      count++
    }
  }
  return count
}

// ==================== 弱口令字典相关方法 ====================

// 加载弱口令字典列表
function loadWeakpassDicts() {
  return weakpassDictRead(() => getWeakpassDictList({
    page: weakpassDictPagination.page,
    pageSize: weakpassDictPagination.pageSize
  }))
}

// 显示弱口令字典编辑表单
function showWeakpassDictForm(row = null) {
  if (row) {
    Object.assign(weakpassDictForm, {
      id: row.id,
      name: row.name,
      description: row.description || '',
      service: row.service,
      content: row.content || '',
      enabled: row.enabled
    })
  } else {
    Object.assign(weakpassDictForm, {
      id: '',
      name: '',
      description: '',
      service: 'common',
      content: '',
      enabled: true
    })
  }
  weakpassDictDialogVisible.value = true
}

// 保存弱口令字典
function handleSaveWeakpassDict() {
  return saveDictionary(weakpassDictForm, weakpassDictFormRef, weakpassDictDialogVisible, saveWeakpassDict, loadWeakpassDicts)
}

// 删除弱口令字典
async function handleDeleteWeakpassDict(row) {
  try {
    await ElMessageBox.confirm(`确定要删除字典 "${row.name}" 吗？`, '确认删除', {
      type: 'warning'
    })
    const res = await deleteWeakpassDict({ id: row.id })
    if (res.code === 0) {
      feedback.success(t('poc.deleteSuccess'))
      loadWeakpassDicts()
    } else {
      feedback.error(t('poc.deleteFailed'))
    }
  } catch (e) {
    if (e !== 'cancel') {
      console.error('删除弱口令字典失败:', e)
    }
  }
}

// 清空自定义弱口令字典
async function handleClearWeakpassDict() {
  try {
    await ElMessageBox.confirm('确定要清空所有自定义字典吗？内置字典不会被删除。', '确认清空', {
      type: 'warning'
    })
    clearWeakpassDictLoading.value = true
    const res = await clearWeakpassDict()
    if (res.code === 0) {
      feedback.success(t('poc.clearedDicts', { count: res.deleted }))
      loadWeakpassDicts()
    } else {
      feedback.error(t('poc.clearFailed'))
    }
  } catch (e) {
    if (e !== 'cancel') {
      console.error('清空弱口令字典失败:', e)
    }
  } finally {
    clearWeakpassDictLoading.value = false
  }
}

// 计算弱口令词条数量
function countWeakpassWords(content) {
  if (!content) return 0
  const lines = content.split('\n')
  let count = 0
  for (const line of lines) {
    const trimmed = line.trim()
    if (trimmed && !trimmed.startsWith('#')) {
      count++
    }
  }
  return count
}

// 获取服务类型标签
function getServiceLabel(service) {
  const opt = serviceOptions.find(o => o.value === service)
  return opt ? opt.label : service
}

// ==================== JSFinder 配置 ====================
const resetError = ref(false)
const { status: listStatus, confirm: listsSaved, reset: resetListStatus, error: listError } =
  useSaveStatus(listDrafts, computed(() => jsfinderSaveLoading.value || jsfinderResetLoading.value))

function applyJSFinderData(data) {
  jsfinderConfig.highRiskRoutes = Array.isArray(data?.highRiskRoutes) ? [...data.highRiskRoutes] : []
  jsfinderConfig.authRequiredKeywords = Array.isArray(data?.authRequiredKeywords) ? [...data.authRequiredKeywords] : []
  jsfinderConfig.sensitiveKeywords = Array.isArray(data?.sensitiveKeywords) ? [...data.sensitiveKeywords] : []
  jsfinderConfig.domainBlacklist = Array.isArray(data?.domainBlacklist) ? [...data.domainBlacklist] : []
}

function jsfinderUpdateText(key, val) {
  // 编辑时保留空格和换行，提交的数据仍沿用原有逐行清理规则。
  listDrafts[key] = val
  jsfinderConfig[key] = val.split('\n').map(s => s.trim()).filter(Boolean)
}

function escapeRegex(str) {
  return str.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
}

function highlightLine(line, query) {
  return line.split(new RegExp(`(${escapeRegex(query)})`, 'gi'))
}

function loadJSFinderConfigData() {
  return jsfinderRead(getJSFinderConfig, res => {
    const data = readConfig(res.data)
    for (const key of Object.keys(jsfinderConfig)) {
      if (!Object.hasOwn(data, key) || (data[key] !== null && !Array.isArray(data[key]))) throw new TypeError('Invalid settings')
    }
    applyJSFinderData(data)
    for (const [key, items] of Object.entries(jsfinderConfig)) listDrafts[key] = items.join('\n')
    resetListStatus()
  })
}

async function handleSaveJSFinderConfig() {
  if (!jsfinderReady.value || jsfinderSaveLoading.value || jsfinderResetLoading.value) return
  listError.value = ''
  resetError.value = false
  jsfinderSaveLoading.value = true
  try {
    const res = await saveJSFinderConfig({
      highRiskRoutes: jsfinderConfig.highRiskRoutes,
      authRequiredKeywords: jsfinderConfig.authRequiredKeywords,
      sensitiveKeywords: jsfinderConfig.sensitiveKeywords,
      domainBlacklist: jsfinderConfig.domainBlacklist
    })
    if (!jsfinderReady.value) return
    if (!successfulResponse(res)) {
      listError.value = t('feedback.failed')
      return
    }
    if (await loadJSFinderConfigData()) listsSaved()
  } catch (error) {
    if (jsfinderReady.value && !error?.sessionExpiredHandled && error?.code !== 401) {
      listError.value = t('feedback.connectionFailed')
    }
  } finally {
    jsfinderSaveLoading.value = false
  }
}

async function handleResetJSFinderConfig() {
  if (!jsfinderReady.value || jsfinderSaveLoading.value || jsfinderResetLoading.value) return
  try {
    await ElMessageBox.confirm(t('poc.jsfinderResetConfirm'), t('common.confirm'), { type: 'warning' })
  } catch (e) {
    return
  }
  if (!jsfinderReady.value || jsfinderSaveLoading.value || jsfinderResetLoading.value) return
  listError.value = ''
  jsfinderResetLoading.value = true
  try {
    const res = await resetJSFinderConfig()
    if (!jsfinderReady.value) return
    if (!successfulResponse(res)) {
      resetError.value = true
      listError.value = t('feedback.resetFailed')
      return
    }
    if (await loadJSFinderConfigData()) listsSaved()
  } catch (error) {
    if (jsfinderReady.value && !error?.sessionExpiredHandled && error?.code !== 401) {
      resetError.value = true
      listError.value = t('feedback.resetFailed')
    }
  } finally {
    jsfinderResetLoading.value = false
  }
}
</script>

<style lang="scss" scoped>
@use "./settings/lists";

// 对话框内容会被 teleport 到 body，样式需置于顶层而非嵌套在 .poc-page 下
.ai-config-link {
  color: var(--el-color-primary);
  font-weight: 500;
}

.validate-logs,
.batch-validate-progress {
  margin-top: 15px;
  border: 1px solid var(--el-border-color);
  border-radius: var(--el-border-radius-base);
  overflow: hidden;
}

.logs-header,
.progress-header {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px 12px;

  .el-tag {
    max-width: 100%;
    height: auto;
    min-height: 20px;
    white-space: normal;
    overflow-wrap: anywhere;
  }
}

.logs-header,
.batch-validate-progress .progress-header {
  padding: 8px 12px;
  background: var(--el-fill-color-light);
  border-bottom: 1px solid var(--el-border-color);
}

.logs-header > span:first-child {
  margin-right: auto;
  font-weight: 600;
}

.progress-header .el-progress {
  flex: 0 1 200px;
  min-width: 0;
}

.logs-content {
  max-height: clamp(160px, 32vh, 300px);
}

.poc-page {
  @include lists.library;

  .jsfinder-list-card {
    border: 1px solid var(--el-border-color-lighter);
    border-radius: 6px;
    padding: 12px 14px;
    background: var(--el-fill-color-blank);
    height: 100%;
    box-sizing: border-box;
  }

  .jsfinder-list-title {
    font-size: 14px;
    font-weight: 600;
    color: var(--el-text-color-primary);
    margin-bottom: 4px;
  }

  .jsfinder-list-hint {
    font-size: 12px;
    color: var(--el-text-color-secondary);
    line-height: 1.5;
    margin-bottom: 10px;
  }

  .jsfinder-search-bar {
    margin-bottom: 16px;
  }

  .jsfinder-match-badge {
    display: inline-block;
    margin-left: 8px;
    padding: 2px 8px;
    background: var(--el-color-warning-light-3);
    color: var(--el-color-warning-dark-2);
    border-radius: 10px;
    font-size: 12px;
    font-weight: 600;
  }

  .jsfinder-match-strip {
    margin-top: 6px;
    padding: 4px 8px;
    background: var(--el-fill-color-light);
    border-radius: 4px;
    font-size: 12px;
    line-height: 1.8;
    max-height: 80px;
    overflow-y: auto;
    border: 1px solid var(--el-border-color-lighter);
  }

  .jsfinder-match-chip {
    display: inline-block;
    margin: 2px 4px 2px 0;
    padding: 0 6px;
    background: var(--el-fill-color-blank);
    border-radius: 3px;
    max-width: 100%;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    vertical-align: middle;
  }

  .jsfinder-highlight {
    background-color: #e6a23c;
    color: #fff;
    padding: 1px 2px;
    border-radius: 2px;
  }

  // 模板库筛选面板（仿官方模板库：筛选项 + 数量统计）
  .template-filters {
    margin-bottom: 15px;
    padding: 12px 15px;
    background: var(--el-fill-color-light);
    border-radius: 6px;

    .filter-row {
      display: flex;
      align-items: center;
      flex-wrap: wrap;
      gap: 8px;

      & + .filter-row {
        margin-top: 10px;
      }
    }

    .filter-row-label {
      flex-shrink: 0;
      font-size: 13px;
      font-weight: 600;
      color: var(--el-text-color-regular);
      min-width: 32px;
    }

    .filter-row-controls {
      display: flex;
      align-items: center;
      flex-wrap: wrap;
      gap: 8px;
      min-width: 0;
      max-width: 100%;
      .el-input, .el-select { max-width: 100%; }
      .el-button + .el-button { margin-left: 0; }
    }

    @media (max-width: 720px) {
      .filter-row-controls, .facet-group { width: 100%; }
      .filter-row-controls {
        .el-input { flex: 1 0 100%; }
        .el-select { flex: 1 0 calc(50% - 4px); min-width: 0; }
        .el-button { flex: 1; }
      }
    }

    .facet-group {
      display: flex;
      align-items: center;
      flex-wrap: wrap;
      gap: 6px;
    }

    .facet-chip {
      display: inline-flex;
      align-items: center;
      gap: 5px;
      padding: 3px 10px;
      font-size: 12px;
      line-height: 20px;
      border: 1px solid var(--el-border-color);
      border-radius: 12px;
      background: var(--el-fill-color-blank);
      color: var(--el-text-color-regular);
      cursor: pointer;
      transition: all 0.2s;

      &:hover {
        border-color: var(--el-color-primary);
        color: var(--el-color-primary);
      }

      &.is-active {
        background: var(--el-color-primary-light-9);
        border-color: var(--el-color-primary);
        color: var(--el-color-primary);
        font-weight: 600;
      }

      &.is-disabled {
        cursor: not-allowed;
        opacity: 0.45;
      }

      .facet-name {
        text-transform: capitalize;
      }

      .facet-count {
        padding: 0 6px;
        font-size: 11px;
        line-height: 16px;
        border-radius: 8px;
        background: var(--el-fill-color);
        color: var(--el-text-color-secondary);
      }

      &.is-active .facet-count {
        background: var(--el-color-primary-light-8);
        color: var(--el-color-primary);
      }

      // 严重级别色点（与官方模板库配色一致）
      .facet-sev-dot {
        width: 8px;
        height: 8px;
        border-radius: 50%;
        flex-shrink: 0;

        &.dot-critical { background: #e74856; }
        &.dot-high { background: #f7630c; }
        &.dot-medium { background: #ffb900; }
        &.dot-low { background: #0078d4; }
        &.dot-info { background: #6b7280; }
      }
    }
  }

  .download-progress {
    padding: 20px 0;
    
    .progress-info {
      margin-top: 15px;
      text-align: center;
      color: var(--el-text-color-secondary);
      font-size: 14px;
      
      .error-text {
        color: var(--el-color-danger);
      }
      
      .template-count {
        display: block;
        margin-top: 8px;
        color: var(--el-color-success);
        font-weight: 500;
      }
    }
  }

  .upload-section {
    .confirm-template-sync {
      height: auto;
      margin-block-start: var(--ui-gap);
      white-space: normal;
      line-height: 1.6;
    }
    .selected-file {
      margin-top: 15px;
      text-align: center;
    }
  }

  .template-content-wrapper {
    :deep(.el-textarea__inner) {
      background-color: var(--code-bg);
      color: var(--code-text);
      border: 1px solid var(--code-border);
    }
  }

  .yaml-editor-wrapper {
    :deep(.el-textarea__inner) {
      background-color: var(--code-bg);
      color: var(--code-text);
      border: 1px solid var(--code-border);
      font-family: 'Consolas', 'Monaco', monospace;
      font-size: 13px;
    }
  }

  .validate-result {
    margin-top: 15px;
    border: 1px solid var(--el-border-color);
    border-radius: 4px;
    overflow: hidden;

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
      color: var(--code-text);
      white-space: pre-wrap;
      word-break: break-all;
      max-height: 300px;
      overflow-y: auto;
    }
  }

  .selected-templates {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
  }

  .batch-validate-results {
    margin-top: 15px;
    border: 1px solid var(--el-border-color);
    border-radius: 4px;
    overflow: hidden;

    .results-header {
      padding: 10px 15px;
      background: var(--el-fill-color-light);
      border-bottom: 1px solid var(--el-border-color);
      display: flex;
      align-items: center;
      font-weight: 500;
    }
  }

  .import-preview {
    margin-top: 15px;
    border: 1px solid var(--el-border-color);
    border-radius: 4px;
    overflow: hidden;

    .preview-header {
      padding: 10px 15px;
      background: var(--el-fill-color-light);
      border-bottom: 1px solid var(--el-border-color);
      display: flex;
      align-items: center;
      font-weight: 500;
    }
  }

  .scan-assets-tip {
    margin-bottom: 15px;
  }

  .scan-assets-result {
    .result-header {
      margin-bottom: 15px;
      display: flex;
      align-items: center;
    }

    .vuln-list {
      margin-top: 15px;
    }
  }
}
</style>
