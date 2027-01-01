<template>
  <div class="role-management-page">
    <AdminPrompt :pending="access.prompt.value" />
    <PageHeading :title="$t('roleManagement.title')"
      :description="locale === 'zh-CN' ? '设置各角色可访问的菜单和管理权限。' : 'Choose which menus and administrative features each role can access.'">
      <el-button type="primary" :disabled="!rolesReady || !menusReady || roleSubmitting" @click="showRoleDialog()">
        <Plus :size="16" />{{ $t('roleManagement.newRole') }}
      </el-button>
    </PageHeading>
    <InlineFeedback :message="savedRole" dismissible @dismiss="savedRole = ''" />
    <el-card class="management-card stacked-rows" shadow="never">
      <div v-if="!denied" class="management-toolbar">
        <el-input
          v-model="searchKeyword"
          :placeholder="$t('roleManagement.searchPlaceholder', '搜索角色名称')"
          clearable
          :aria-label="$t('roleManagement.searchPlaceholder')"
        >
          <template #prefix><Search :size="16" /></template>
        </el-input>
      </div>
      <el-alert v-if="denied" :title="t('error.forbidden')" type="warning" show-icon :closable="false" />
      <ReadFailure v-else-if="roleFailed || menuFailed" @retry="reload" />
      <p v-else-if="!rolesReady || !menusReady" role="status">{{ t('common.loading') }}</p>
      <el-table v-else :data="pagedRoleList" v-fit-table max-height="var(--list-height, 55dvh)">
        <el-table-column prop="name" :label="$t('roleManagement.roleName')" min-width="152">
          <template #default="{ row }">
            <strong class="role-name">{{ roleText(t, row) || row.name }}</strong>
            <code v-if="row.displayName && row.displayName !== row.name" class="role-key">{{ row.name }}</code>
          </template>
        </el-table-column>
        <el-table-column prop="description" :label="$t('common.description')" min-width="172">
          <template #default="{ row }"><ListDescription :text="roleText(t, row, 'description')" /></template>
        </el-table-column>
        <el-table-column :label="$t('roleManagement.menuPermissions')" min-width="205">
          <template #default="{ row }">
            <span v-if="!displayedPermissions.get(row)?.length" class="no-perms">{{
              $t('roleManagement.noPermissions')
            }}</span>
            <div v-else class="permission-list" @keydown.esc="permissionPopovers.get(row)?.hide()">
              <span v-for="path in displayedPermissions.get(row).slice(0, 2)" :key="path">{{ pathLabel(path) }}</span>
              <el-popover v-if="displayedPermissions.get(row).length > 2"
                :ref="popover => permissionPopovers.set(row, popover)"
                trigger="click" placement="bottom-start" :hide-after="0"
                :title="$t('roleManagement.menuPermissions')" :width="280">
                <template #reference>
                  <button type="button" :aria-label="$t('roleManagement.menuPermissions') + ' ' + displayedPermissions.get(row).length">
                    +{{ displayedPermissions.get(row).length - 2 }}
                  </button>
                </template>
                <div class="permission-list permission-details">
                  <span v-for="path in displayedPermissions.get(row)" :key="path">{{ pathLabel(path) }}</span>
                </div>
              </el-popover>
            </div>
          </template>
        </el-table-column>
        <el-table-column :label="$t('common.type')" width="100" class-name="row-status">
          <template #default="{ row }">
            {{ row.isBuiltIn ? $t('roleManagement.builtIn') : $t('common.custom') }}
          </template>
        </el-table-column>
        <el-table-column :label="$t('roleManagement.superadmin')" width="120">
          <template #default="{ row }">
            <span class="field-label">{{ $t('roleManagement.superadmin') }}</span>
            <span v-if="row.isSuperadmin" class="admin-role"><ShieldCheck :size="16" />{{ $t('common.yes') }}</span>
            <span v-else class="no-perms">{{ $t('common.no') }}</span>
          </template>
        </el-table-column>
        <el-table-column :label="$t('common.operation')" width="140" fixed="right" class-name="row-actions">
          <template #default="{ row }">
            <el-button type="primary" link size="small" @click="showRoleDialog(row)">{{
              row.name === 'superadmin' ? $t('common.detail') : $t('common.edit')
            }}</el-button>
            <el-button
              v-if="canDeleteRole(row)"
              type="danger"
              link
              size="small"
              :loading="deleting.has(row.name)"
              @click="handleDeleteRole(row)"
            >{{ $t('common.delete') }}</el-button>
          </template>
        </el-table-column>
      </el-table>
      <div class="management-pagination" v-if="rolesReady && menusReady">
        <el-pagination
          v-model:current-page="currentPage"
          v-model:page-size="pageSize"
          :total="filteredRoleList.length"
          :page-sizes="[10, 20, 50]"
          layout="total, sizes, prev, pager, next"
        />
      </div>
    </el-card>

    <AppDrawer
      v-model="roleDialogVisible"
      :title="isReadonlyRole ? displayNameInput || roleForm.name : roleForm.id ? $t('roleManagement.editRole') : $t('roleManagement.newRole')"
      size="720px"
      :read-only="isReadonlyRole"
      :locked="roleSubmitting"
    >
      <div v-if="recoveryMessage" class="account-write-recovery" role="status">
        <el-alert :type="writeBlocked ? 'warning' : 'info'" :title="recoveryMessage" :closable="false" />
        <el-button v-if="writeBlocked" :loading="checking" @click="recovery.checkAgain()">
          {{ locale === 'zh-CN' ? '重新核对' : 'Check again' }}
        </el-button>
      </div>
      <el-alert v-else-if="versionProblem" type="warning" :title="versionWarning" :closable="false" />
      <el-form :key="roleFormVersion" ref="roleFormRef" :model="roleForm" :rules="roleRules" :validate-on-rule-change="false" :disabled="roleSubmitting || !rolesReady || !menusReady" label-position="top" class="role-form" @submit.prevent="handleRoleSubmit">
        <el-form-item :label="$t('roleManagement.roleName')" prop="name">
          <el-input v-model="roleForm.name" :placeholder="$t('roleManagement.pleaseEnterRoleName')" :disabled="!!roleForm.id" />
          <div v-if="!roleForm.id" class="form-tip">{{ $t('roleManagement.roleNameTip') }}</div>
        </el-form-item>
        <el-form-item :label="$t('roleManagement.displayName')" prop="displayName">
          <el-input v-model="displayNameInput" :placeholder="$t('roleManagement.pleaseEnterDisplayName')" :disabled="isReadonlyRole" />
        </el-form-item>
        <el-form-item :label="$t('common.description')">
          <el-input
            v-model="descriptionInput"
            type="textarea"
            :rows="2"
            :placeholder="$t('roleManagement.pleaseEnterDescription')"
            :disabled="isReadonlyRole"
          />
        </el-form-item>
        <el-form-item :label="$t('roleManagement.menuPermissions')">
          <div class="menu-perm-panel">
            <div class="menu-perm-toolbar">
              <el-button link type="primary" size="small" :disabled="isReadonlyRole" @click="selectAllMenus">{{
                $t('roleManagement.selectAll')
              }}</el-button>
              <el-button link type="primary" size="small" :disabled="isReadonlyRole" @click="clearAllMenus">{{
                $t('roleManagement.clearAll')
              }}</el-button>
              <span class="menu-perm-count">
                {{ $t('roleManagement.selectedCount', { count: menuCounts.visible }) }}
                <span v-if="menuCounts.unavailable" class="unavailable-count">
                  {{ $t('roleManagement.unavailableCount', { count: menuCounts.unavailable }) }}
                </span>
              </span>
            </div>
            <div v-for="group in menuGroups" :key="group.key" class="menu-perm-group">
              <el-checkbox
                :model-value="groupState(group).all"
                :indeterminate="groupState(group).some"
                :disabled="isReadonlyRole"
                @change="toggleGroup(group, $event)"
              >{{ group.label }}</el-checkbox>
              <el-checkbox-group
                v-model="roleForm.menuPaths"
                class="menu-perm-items"
                :disabled="isReadonlyRole"
              >
                <el-checkbox
                  v-for="child in group.children"
                  :key="child.path"
                  :value="child.path"
                >{{ child.label }}</el-checkbox>
              </el-checkbox-group>
            </div>
          </div>
        </el-form-item>
        <el-form-item v-if="roleForm.id && !roleForm.isBuiltIn && !isReadonlyRole" :label="$t('roleManagement.superadmin')">
          <el-switch v-model="roleForm.isSuperadmin" />
          <span class="form-tip">{{ $t('roleManagement.superadminTip') }}</span>
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button :disabled="roleSubmitting" @click="roleDialogVisible = false">{{ $t(isReadonlyRole ? 'common.close' : 'common.cancel') }}</el-button>
        <el-button
          v-if="!isReadonlyRole"
          type="primary"
          :loading="roleSubmitting"
          :disabled="writeBlocked || !rolesReady || !menusReady"
          @click="handleRoleSubmit"
        >{{ $t('common.confirm') }}</el-button>
      </template>
    </AppDrawer>
  </div>
</template>

<script setup>
import AppDrawer from '@/components/common/AppDrawer.vue'
import InlineFeedback from '@/components/common/InlineFeedback.vue'
import { vFitTable } from '@/directives/fitTable'
import PageHeading from '@/components/common/PageHeading.vue'
import ReadFailure from '@/components/common/ReadFailure.vue'
import { useReadState, readList } from '@/composables/useReadState'
import { usePageRefresh } from '@/composables/usePageRefresh'
import { ref, computed, onMounted, toRaw, watch } from 'vue'
import { clearFeedback, feedback } from '@/utils/feedback'
import { Plus, Search, ShieldCheck } from 'lucide-vue-next'
import { useI18n } from 'vue-i18n'
import { revalidateErrors } from '@/utils/validators'
import {
  getRoleList, createRole, updateRole, deleteRole,
  getRoleMenuOptions
} from '@/api/auth'
import { useUserStore } from '@/stores/user'
import { buildMenu, buildMenuGroups } from '@/config/menu'
import { roleText } from './roleText'
import ListDescription from './ListDescription.vue'
import { responseCode, showSaveError, AdminPrompt, useAdminAccess, useAdminValidation } from './saveFeedback'
import { accountNameState, accountWrite, useAccountWriteRecovery } from './useAccountWriteRecovery'

const { t, locale } = useI18n()
const userStore = useUserStore()

const { run: readRoles, failed: roleFailed, ready: rolesReady, invalidate: invalidateRoles } = useReadState()
const { run: readMenus, failed: menuFailed, ready: menusReady, invalidate: invalidateMenus } = useReadState()
const access = useAdminAccess(userStore, '/settings-role', clearAccess)
const { denied } = access
const deleting = ref(new Set())
const roleList = ref([])
const allMenuPaths = ref([])

// 搜索与分页
const searchKeyword = ref('')
const currentPage = ref(1)
const pageSize = ref(10)
watch([searchKeyword, pageSize], () => { currentPage.value = 1 })

// 按整份列表核对唯一性，搜索和分页不能让重复键重新可用。
const roleDirectory = computed(() => {
  const rows = roleList.value.filter(row => row != null)
  const byId = new Map()
  const byName = new Map()
  for (const row of rows) {
    byId.set(row.id, byId.has(row.id) ? null : toRaw(row))
    byName.set(row.name, byName.has(row.name) ? null : toRaw(row))
  }
  return { rows, byId, byName }
})

const filteredRoleList = computed(() => {
  const { rows } = roleDirectory.value
  if (!searchKeyword.value) return rows
  const kw = searchKeyword.value.toLowerCase()
  return rows.filter(r => r.name?.toLowerCase().includes(kw) || roleText(t, r).toLowerCase().includes(kw))
})

watch(() => filteredRoleList.value.length, count => {
  currentPage.value = Math.min(currentPage.value, Math.max(1, Math.ceil(count / pageSize.value)))
})

const pagedRoleList = computed(() => {
  const start = (currentPage.value - 1) * pageSize.value
  return filteredRoleList.value.slice(start, start + pageSize.value)
})

const permissionPopovers = new WeakMap()
// 仅对当前页展示的路径去重，保留编辑和保存时用于对照的原始权限数组。
const displayedPermissions = computed(() => new Map(
  pagedRoleList.value.map(row => [row, [...new Set(row.menuPaths ?? [])]])
))

const savedRole = ref('')
const roleDialogVisible = ref(false)
const roleSubmitting = ref(false)
const roleFormRef = ref()
const roleFormVersion = ref(0)
revalidateErrors(locale, roleFormRef)
let originalMenus = []
let originalAdmin = false
let originalRole = null
const roleForm = ref({
  id: '', name: '', displayName: '', description: '', menuPaths: [], isBuiltIn: false, isSuperadmin: false
})
const validateRole = useAdminValidation(roleFormRef, roleForm)
const recovery = useAccountWriteRecovery({
  access, form: roleForm, key: 'name', locale, reload,
  lookup: name => accountNameState(roleList.value, 'name', name)
})
const { blocked: writeBlocked, checking, message: recoveryMessage } = recovery

// Keep the saved values intact when only the locale or menu selection changes.
const editedFields = ref({})
function editableRoleText(field) {
  return computed({
    get: () => editedFields.value[field] ? roleForm.value[field] : roleText(t, roleForm.value, field),
    set(value) {
      editedFields.value[field] = true
      roleForm.value[field] = value
    }
  })
}
const displayNameInput = editableRoleText('displayName')
const descriptionInput = editableRoleText('description')

// superadmin 为系统兜底角色，后端禁止修改，此处仅供查看
function hasRevision(row) {
  return typeof row.revision === 'string' && /^(initial|[a-f0-9]{24})$/.test(row.revision)
}
function uniqueRole(row) {
  if (![row.id, row.name].every(value => typeof value === 'string' && value && value.trim() === value)) return null
  const { byId, byName } = roleDirectory.value
  const current = byId.get(row.id)
  return current && byName.get(row.name) === current ? current : null
}
const versionProblem = computed(() => {
  const form = roleForm.value
  if (!originalRole) return form.id !== ''
  if (writeBlocked.value || !hasRevision(form) || form.id !== originalRole.id ||
      form.name !== originalRole.name || form.revision !== originalRole.revision) return true
  return rolesReady.value && uniqueRole(form)?.revision !== form.revision
})
const versionWarning = computed(() => locale.value === 'zh-CN'
  ? '角色已变更或版本不可用。请先核对当前输入，再关闭窗口并刷新列表。'
  : 'This role has changed or its version is unavailable. Review your edits, close the dialog and refresh the list.')
const isReadonlyRole = computed(() => versionProblem.value || (!!roleForm.value.id && roleForm.value.name === 'superadmin'))
const validRoleName = /^[a-z][a-z0-9_]{1,31}$/
const validDisplayName = value => typeof value === 'string' && !!value.trim() && Array.from(value.trim()).length <= 64
const displayNameMessage = computed(() => locale.value === 'zh-CN' ? '显示名须为 1 至 64 个字符' : 'Use 1 to 64 characters for the display name.')

const roleRules = computed(() => ({
  name: [{ required: true, pattern: validRoleName, message: t('roleManagement.roleNameTip'), trigger: 'blur' }],
  displayName: [{ required: true, validator: (_rule, value, done) => done(validDisplayName(value) ? undefined : new Error(displayNameMessage.value)), trigger: 'blur' }]
}))

// 按侧边栏分组展示可授权菜单，与实际菜单结构保持一致
const adminMenus = new Set(buildMenu(t).flatMap(item => item.items || item)
  .filter(item => item.adminOnly).map(item => item.index))
const assignablePaths = computed(() => {
  const form = roleForm.value
  if (form.id && ['admin', 'superadmin'].includes(form.name)) return allMenuPaths.value
  return allMenuPaths.value.filter(path => path !== '/settings-mcp' &&
    ((form.id && form.isSuperadmin) || !adminMenus.has(path)))
})
const menuGroups = computed(() => buildMenuGroups(t, assignablePaths.value))
// 只按实际显示的复选框计数。未显示的历史权限仍保留在原表单中。
const menuCounts = computed(() => {
  const available = new Set(menuGroups.value.flatMap(group => group.children.map(item => item.path)))
  const selected = new Set(roleForm.value.menuPaths)
  const visible = [...selected].filter(path => available.has(path)).length
  return { visible, unavailable: selected.size - visible }
})
watch(() => roleForm.value.isSuperadmin, admin => {
  if (!admin && roleDialogVisible.value && roleForm.value.id && menusReady.value) {
    roleForm.value.menuPaths = roleForm.value.menuPaths.filter(path => assignablePaths.value.includes(path))
  }
}, { flush: 'sync' })

// path → 菜单名映射，用于列表页把路径显示为可读名称
const pathLabelMap = computed(() => {
  const map = {}
  for (const group of buildMenuGroups(t, allMenuPaths.value)) {
    for (const child of group.children) map[child.path] = child.label
  }
  return map
})

function pathLabel(path) {
  return pathLabelMap.value[path] || path
}

// groupState 计算分组勾选态：all 全选、some 半选
function groupState(group) {
  const selected = group.children.filter(c => roleForm.value.menuPaths.includes(c.path)).length
  return { all: selected === group.children.length, some: selected > 0 && selected < group.children.length }
}

function toggleGroup(group, checked) {
  const paths = group.children.map(c => c.path)
  const current = new Set(roleForm.value.menuPaths)
  paths.forEach(p => checked ? current.add(p) : current.delete(p))
  roleForm.value.menuPaths = assignablePaths.value.filter(p => current.has(p))
}

function selectAllMenus() {
  roleForm.value.menuPaths = [...assignablePaths.value]
}

function clearAllMenus() {
  roleForm.value.menuPaths = []
}

onMounted(reload)
usePageRefresh(reload)

function clearAccess() {
  savedRole.value = ''
  invalidateRoles()
  invalidateMenus()
  roleDialogVisible.value = false
  roleSubmitting.value = false
  deleting.value.clear()
  originalMenus = []
  originalAdmin = false
  originalRole = null
  editedFields.value = {}
  recovery.clear()
  roleForm.value = { id: '', name: '', displayName: '', description: '', menuPaths: [], isBuiltIn: false, isSuperadmin: false }
  roleList.value = []
  allMenuPaths.value = []
  searchKeyword.value = ''
}

function reload() {
  if (!access.resume()) return false
  const menus = access.read(readMenus, () => getRoleMenuOptions({ silentError: true }), res => {
    if (!Array.isArray(res.menuPaths) || !res.menuPaths.every(path => typeof path === 'string')) {
      throw new Error('Missing role menu options')
    }
    allMenuPaths.value = res.menuPaths
  }, () => { allMenuPaths.value = [] })
  return Promise.all([loadRoleList(), menus])
}

function loadRoleList() {
  if (denied.value) return false
  return access.read(readRoles, () => getRoleList({}, { silentError: true }), res => {
    const rows = readList(res)
    const total = (res.data ?? res).total
    if (total !== undefined && total !== rows.length) throw new Error('Incomplete role list')
    roleList.value = rows.map(row => ({ ...row }))
    recovery.observe(roleList.value)
  }, () => { roleList.value = [] })
}

function showRoleDialog(row = null) {
  savedRole.value = ''
  if (!access.active() || !rolesReady.value || !menusReady.value || roleSubmitting.value || checking.value) return
  if (row && !row.id) return
  recovery.open()
  originalRole = row ? { id: row.id, name: row.name, revision: row.revision } : null
  editedFields.value = {}
  if (row) {
    roleForm.value = {
      id: row.id,
      revision: row.revision,
      name: row.name,
      displayName: row.displayName,
      description: row.description || '',
      menuPaths: [...(row.menuPaths || [])],
      isBuiltIn: row.isBuiltIn || false,
      isSuperadmin: row.isSuperadmin || false
    }
  } else {
    roleForm.value = {
      id: '', name: '', displayName: '', description: '', menuPaths: [], isBuiltIn: false, isSuperadmin: false
    }
  }
  originalMenus = [...roleForm.value.menuPaths]
  originalAdmin = roleForm.value.isSuperadmin
  // 每次打开都隔离旧表单的校验状态，包括尚未结束的校验。
  roleFormVersion.value++
  roleDialogVisible.value = true
}

async function handleRoleSubmit() {
  const current = access.capture()
  const form = roleForm.value
  const canSave = () => current() && roleDialogVisible.value && !roleSubmitting.value && form === roleForm.value &&
    rolesReady.value && menusReady.value && !isReadonlyRole.value && !writeBlocked.value
  if (!canSave()) return
  return validateRole(() => {
    if (canSave()) return saveRole(form, current)
  })
}

async function saveRole(form, current) {
  const operation = 'role-save'
  if (!validRoleName.test(form.name) || !validDisplayName(form.displayName)) {
    feedback.error(validRoleName.test(form.name) ? displayNameMessage.value : t('roleManagement.roleNameTip'), operation)
    return
  }
  roleSubmitting.value = true
  try {
    const payload = {
      name: roleForm.value.name,
      displayName: form.displayName.trim(),
      description: roleForm.value.description
    }
    // 只改显示名或描述时保留旧菜单，避免清空当前不可见的历史选项。
    if (form.id) payload.revision = form.revision
    if (!form.id || form.isSuperadmin !== originalAdmin ||
        form.menuPaths.length !== originalMenus.length || form.menuPaths.some(path => !originalMenus.includes(path))) {
      payload.menuPaths = form.menuPaths.filter(path => assignablePaths.value.includes(path))
    }
    if (roleForm.value.id && !roleForm.value.isBuiltIn) payload.isSuperadmin = roleForm.value.isSuperadmin
    const { loginRevision, loginSessionId, userId, role } = userStore
    const { response: res, ok, uncertain, conflict } = await accountWrite(() =>
      form.id ? updateRole(payload) : createRole(payload))
    // 修改本人的角色后可能已无权读取列表。即使离开页面，也要先核验原登录的菜单。
    if (form.id && form.name === role && ok &&
        userStore.loginRevision === loginRevision && userStore.loginSessionId === loginSessionId &&
        userStore.userId === userId && userStore.role === role && userStore.isCurrentLogin()) {
      await userStore.syncMenus()
    }
    if (!current()) return
    if (ok) {
      clearFeedback(operation)
      savedRole.value = t('feedback.permissions', { name: payload.displayName || payload.name })
      roleDialogVisible.value = false
      await loadRoleList()
    } else if (form.id && conflict) {
      await recovery.recover()
    } else {
      const msg = res?.code === 0 ? res.data?.msg : res?.msg
      const code = responseCode(res)
      if ([400, 409].includes(code) && (msg === '角色名已存在' || msg === '角色名已存在，请刷新后重试')) {
        feedback.error(locale.value === 'zh-CN' ? '该角色名称已被使用，请选择其他名称。' : 'This role name is already in use.', operation)
      } else if (code === 400 && msg === '不能使用内置角色名') {
        feedback.error(locale.value === 'zh-CN' ? '该名称为内置角色保留，请选择其他名称。' : 'This name is reserved for a built-in role.', operation)
      } else {
        showSaveError(t, res, { operation })
      }
      if (uncertain) await recovery.recover(payload.name)
    }
  } catch (error) {
    if (current()) showSaveError(t, error, { operation })
  } finally {
    if (current()) roleSubmitting.value = false
  }
}

function canDeleteRole(row) {
  if (!row || row.isBuiltIn || !hasRevision(row)) return false
  return uniqueRole(row) === toRaw(row)
}

function warnRoleChanged() {
  feedback.warning(locale.value === 'zh-CN' ? '角色已变更，请核对最新列表' : 'The role has changed. Check the refreshed list.')
}

async function handleDeleteRole(row) {
  const current = access.capture()
  if (!current() || !rolesReady.value || !menusReady.value || !canDeleteRole(row) || deleting.value.has(row.name)) return
  // 显示名可能重名。提示、请求和操作锁都绑定打开确认框时的角色键。
  const { id, name, displayName, revision, isBuiltIn, isSuperadmin } = row
  const label = displayName && displayName !== name ? `${displayName} (${name})` : name
  deleting.value.add(name)
  try {
    const confirmed = await access.confirm(() => ({
      message: t('roleManagement.confirmDelete', { name: label }),
      type: 'danger'
    }))
    if (!confirmed || !current() || !rolesReady.value || !menusReady.value) return
    if (!canDeleteRole(row) || row.id !== id || row.name !== name || row.revision !== revision ||
        row.displayName !== displayName || row.isBuiltIn !== isBuiltIn || row.isSuperadmin !== isSuperadmin) {
      warnRoleChanged()
      return
    }
    const { response: res, ok, uncertain, conflict } = await accountWrite(() =>
      deleteRole({ name, revision }))
    if (!current()) return
    if (ok) {
      feedback.success(t('common.deleteSuccess'))
      loadRoleList()
    } else if (conflict) {
      warnRoleChanged()
      await loadRoleList()
    } else {
      showSaveError(t, res, { fallback: 'common.deleteFailed' })
      if (uncertain) await loadRoleList()
    }
  } catch (error) {
    if (current()) showSaveError(t, error, { fallback: 'common.deleteFailed' })
  } finally {
    if (current()) deleting.value.delete(name)
  }
}
</script>

<style scoped lang="scss">
@use './lists' as lists;
@include lists.management;

.role-name { color: var(--ui-text); font-weight: 550; word-break: normal; overflow-wrap: anywhere; }
.role-key {
  display: block;
  font-size: 12px;
  color: var(--ui-muted);
  overflow-wrap: anywhere;
}
.admin-role { display: inline-flex; align-items: center; gap: 6px; }
.permission-list {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 5px;
}
.permission-list span, .permission-list button {
  padding: 3px 7px;
  font: inherit;
  color: var(--ui-text);
  background: hsl(var(--muted));
  line-height: 1.5;
  font-size: 12px;
  border-radius: 5px;
  overflow-wrap: anywhere;
}
.permission-list button { border: 1px solid var(--ui-border); background: var(--ui-surface); cursor: pointer; }
.permission-list button:hover { background: var(--ui-soft); }
.permission-details { max-height: min(320px, 45dvh); overflow: auto; }
@media (min-width: 720px) {
  .role-form {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    column-gap: 16px;
  }
  .role-form > :nth-child(n+3) { grid-column: 1 / -1; }
}

.no-perms {
  font-size: 12px;
  color: var(--el-text-color-secondary);
}

.form-tip {
  font-size: 12px;
  color: var(--el-text-color-secondary);
  line-height: 1.6;
  margin-top: 4px;
  width: 100%;
}

.menu-perm-panel {
  width: 100%;
  max-height: clamp(210px, 35dvh, 420px);
  overflow-y: auto;
  padding: 8px 12px;
  border: 1px solid var(--el-border-color-light);
  border-radius: 8px;
}

.menu-perm-toolbar {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  position: sticky;
  top: -8px;
  padding-top: 8px;
  z-index: 2;
  background: var(--ui-surface);
  gap: 12px;
  padding-bottom: 8px;
  border-bottom: 1px solid var(--el-border-color-lighter);
}

.menu-perm-count {
  display: flex;
  flex-wrap: wrap;
  gap: 4px 12px;
  margin-left: auto;
  font-size: 12px;
  color: var(--el-text-color-secondary);
}

.menu-perm-group {
  padding: 8px 0;
  > .el-checkbox :deep(.el-checkbox__label) { font-weight: 600; }
}

.menu-perm-group + .menu-perm-group {
  border-top: 1px solid var(--el-border-color-lighter);
}

.menu-perm-items {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(145px, 100%), 1fr));
  gap: 4px 12px;
  padding-left: 24px;
}
.menu-perm-group .el-checkbox {
  margin: 0;
  min-height: 32px;
  height: auto;
  white-space: normal;
}
</style>
