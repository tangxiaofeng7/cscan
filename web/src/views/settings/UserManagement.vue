<template>
  <div class="user-management-page">
    <AdminPrompt :pending="access.prompt.value" />
    <PageHeading :title="$t('navigation.userManagement')"
      :description="locale === 'zh-CN' ? '管理用户账号、分配角色并审核注册申请。' : 'Manage user accounts, assign roles and review registration requests.'">
      <el-button type="primary" :disabled="!usersReady || !rolesReady || userSubmitting" @click="showUserDialog()">
        <Plus :size="16" />{{ $t('user.newUser') }}
      </el-button>
    </PageHeading>
    <el-card class="management-card stacked-rows" shadow="never">
      <div v-if="!denied" class="management-toolbar">
        <el-input
          v-model="searchKeyword"
          :placeholder="$t('user.searchPlaceholder', '搜索用户名')"
          clearable
          :aria-label="$t('user.searchPlaceholder')"
        >
          <template #prefix><Search :size="16" /></template>
        </el-input>
        <el-select v-model="filterRole" class="account-role-select" popper-class="account-role-popper"
          fit-input-width :placeholder="$t('user.role')" :aria-label="$t('user.role')" clearable>
          <el-option
            v-for="r in roleOptions"
            :key="r.name"
            :label="roleLabel(r.name)"
            :value="r.name"
          />
        </el-select>
      </div>
      <el-alert v-if="denied" :title="t('error.forbidden')" type="warning" show-icon :closable="false" />
      <ReadFailure v-else-if="userFailed || roleFailed" @retry="reload" />
      <p v-else-if="!usersReady || !rolesReady" role="status">{{ t('common.loading') }}</p>
      <el-table v-else :data="userList" v-fit-table max-height="var(--list-height, 55dvh)">
        <el-table-column prop="username" :label="$t('user.userName')" min-width="180">
          <template #default="{ row }">
            <div class="user-name">
              <AccountAvatar :size="34" :src="row.avatar" :name="row.username" />
              <strong>{{ row.username }}</strong>
            </div>
          </template>
        </el-table-column>
        <el-table-column prop="role" :label="$t('user.role')" :min-width="locale === 'en-US' ? 156 : 120">
          <template #default="{ row }">
            <span class="role-name">
              <ShieldCheck v-if="isAdminRole(row.role)" :size="16" />
              <UserRound v-else :size="16" />
              {{ roleLabel(row.role) }}
            </span>
          </template>
        </el-table-column>
        <el-table-column prop="status" :label="$t('common.status')" min-width="106" class-name="row-status">
          <template #default="{ row }">
            <span class="user-status" :data-status="row.status">
              {{ row.status === 'enable' ? $t('common.enabled') :
                row.status === 'pending' ? $t('userManagement.status.pending') : $t('common.disabled') }}
            </span>
          </template>
        </el-table-column>
        <el-table-column :label="$t('common.operation')" :width="locale === 'zh-CN' ? 250 : 330" fixed="right" class-name="row-actions">
          <template #default="{ row }">
            <el-button type="primary" link size="small" @click="showUserDialog(row)">{{ $t('common.edit') }}</el-button>
            <el-button
              type="primary"
              link
              size="small"
              @click="showResetPasswordDialog(row)"
            >{{ $t('user.resetPassword') }}</el-button>
            <el-button
              v-if="row.status === 'pending'"
              type="success"
              link
              size="small"
              :disabled="pendingRows.has(row.id)"
              @click="handleApproveUser(row)"
            >{{ $t('userManagement.actions.approve') }}</el-button>
            <el-button
              v-if="row.id !== userStore.userId"
              type="danger"
              link
              size="small"
              :disabled="pendingRows.has(row.id)"
              @click="handleDeleteUser(row)"
            >{{ $t('common.delete') }}</el-button>
          </template>
        </el-table-column>
      </el-table>
      <div v-if="usersReady && rolesReady" class="management-pagination">
        <el-pagination
          v-model:current-page="currentPage"
          v-model:page-size="pageSize"
          :total="userTotal"
          :page-sizes="[10, 20, 50]"
          layout="total, sizes, prev, pager, next"
        />
      </div>
    </el-card>

    <AppDrawer
      v-model="userDialogVisible"
      :title="userForm.id ? $t('user.editUser') : $t('user.newUser')"
      size="500px"
      :locked="userSubmitting"
    >
      <div v-if="recoveryMessage" class="account-write-recovery" role="status">
        <el-alert :type="writeBlocked ? 'warning' : 'info'" :title="recoveryMessage" :closable="false" />
        <el-button v-if="writeBlocked" :loading="checking" @click="recovery.checkAgain()">
          {{ locale === 'zh-CN' ? '重新核对' : 'Check again' }}
        </el-button>
      </div>
      <el-alert v-else-if="staleUser" type="warning" :title="t('accountFeedback.accountChanged')" :closable="false" />
      <el-form :key="userFormVersion" ref="userFormRef" :model="userForm" :rules="userRules" :validate-on-rule-change="false" :disabled="userSubmitting || staleUser || !usersReady || !rolesReady" label-position="top">
        <el-form-item :label="$t('user.avatar')">
          <div class="avatar-updater">
            <AccountAvatar :size="64" :name="userForm.username" :src="userForm.avatar" />
            <el-upload
              :show-file-list="false"
              :before-upload="handleAvatarBeforeUpload"
              :http-request="handleAvatarUpload"
              :accept="'image/png,image/jpeg,image/gif,image/webp'"
              class="avatar-upload-btn"
            >
              <span class="el-button el-button--small">{{ $t('user.changeAvatar') }}</span>
              <template #tip>
                <div class="avatar-tip">{{ $t('user.avatarTip', 'JPG/PNG/GIF/WebP, 最大 2MB') }}</div>
              </template>
            </el-upload>
            <el-button v-if="userForm.avatar" text type="danger" size="small" @click="clearAvatar">
              {{ $t('common.delete') }}
            </el-button>
          </div>
        </el-form-item>
        <el-form-item :label="$t('user.userName')" prop="username">
          <el-input v-model="userForm.username" :placeholder="$t('user.pleaseEnterUsername')" />
        </el-form-item>
        <el-form-item v-if="!userForm.id" :label="$t('user.password')" prop="password">
          <el-input v-model="userForm.password" type="password" :placeholder="$t('user.pleaseEnterPassword')" />
        </el-form-item>
        <el-form-item :label="$t('user.role')" prop="role">
          <el-select v-model="userForm.role" class="account-role-select" popper-class="account-role-popper"
            fit-input-width :placeholder="$t('user.pleaseSelectRole')" :disabled="isSuperadminRow">
            <el-option v-if="isSuperadminRow && userForm.role === 'superadmin'"
              value="superadmin" :label="roleLabel('superadmin')" disabled />
            <el-option
              v-for="r in assignableRoles"
              :key="r.name"
              :label="roleLabel(r.name)"
              :value="r.name"
            >
              <span>{{ roleText(t, r) || r.name }}</span>
              <span class="role-option-name">{{ r.name }}</span>
            </el-option>
          </el-select>
        </el-form-item>
        <el-form-item :label="$t('common.status')" prop="status">
          <el-select v-model="userForm.status" :placeholder="$t('user.pleaseSelectStatus')" :disabled="isSuperadminRow || userForm.role === 'admin'">
            <el-option v-if="originalUser?.status === 'pending'" value="pending"
              :label="$t('userManagement.status.pending')" disabled />
            <el-option :label="$t('common.enabled')" value="enable" />
            <el-option :label="$t('common.disabled')" value="disable" />
          </el-select>
          <div v-if="isSuperadminRow" class="form-tip">{{
            $t('user.adminStatusLockTip', '管理员账号状态与角色受保护，不允许修改')
          }}</div>
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button :disabled="userSubmitting" @click="userDialogVisible = false">{{ $t('common.cancel') }}</el-button>
        <el-button
          type="primary"
          :loading="userSubmitting"
          :disabled="avatarUploading || writeBlocked || staleUser || !usersReady || !rolesReady"
          @click="handleUserSubmit"
        >{{ $t('common.confirm') }}</el-button>
      </template>
    </AppDrawer>

    <AppDrawer v-model="resetPasswordVisible" :title="$t('user.resetPassword')" size="440px" :locked="resetting">
      <p v-if="resetTarget" class="reset-target">
        <span>{{ t('user.userName') }}</span>
        <bdi>{{ resetTarget.username }}</bdi>
      </p>
      <el-alert v-if="staleReset" type="warning" :title="t('accountFeedback.accountChanged')" :closable="false" />
      <el-form v-else :key="resetFormVersion" ref="resetFormRef" :disabled="resetting || !usersReady || !rolesReady"
        :model="resetForm" :rules="resetRules" :validate-on-rule-change="false" label-position="top">
        <el-form-item v-if="isResetSelf" :label="$t('user.oldPassword')" prop="oldPassword">
          <el-input
            v-model="resetForm.oldPassword"
            type="password"
            :placeholder="$t('user.pleaseEnterOldPassword')"
            show-password
          />
        </el-form-item>
        <el-form-item :label="$t('user.newPassword')" prop="newPassword">
          <el-input
            v-model="resetForm.newPassword"
            type="password"
            :placeholder="$t('user.pleaseEnterNewPassword')"
            show-password
          />
        </el-form-item>
        <el-form-item :label="$t('user.confirmPassword')" prop="confirmPassword">
          <el-input
            v-model="resetForm.confirmPassword"
            type="password"
            :placeholder="$t('user.pleaseConfirmPassword')"
            show-password
          />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button :disabled="resetting" @click="resetPasswordVisible = false">{{ $t('common.cancel') }}</el-button>
        <el-button
          type="primary"
          :loading="resetting"
          :disabled="staleReset || !usersReady || !rolesReady"
          @click="handleResetPassword"
        >{{ $t('common.confirm') }}</el-button>
      </template>
    </AppDrawer>
  </div>
</template>

<script setup>
import AppDrawer from '@/components/common/AppDrawer.vue'
import { vFitTable } from '@/directives/fitTable'
import PageHeading from '@/components/common/PageHeading.vue'
import ReadFailure from '@/components/common/ReadFailure.vue'
import { useReadState, readList, successfulResponse } from '@/composables/useReadState'
import { usePageRefresh } from '@/composables/usePageRefresh'
import { useAvatarEditor } from '@/composables/useAvatarEditor'
import AccountAvatar from './AccountAvatar.vue'
import { roleText } from './roleText'
import { responseCode, showSaveError, AdminPrompt, useAdminAccess, useAdminValidation } from './saveFeedback'
import { accountNameState, accountWrite, accountWriteSucceeded, useAccountWriteRecovery } from './useAccountWriteRecovery'
import { ref, computed, onMounted, watch } from 'vue'
import { useRouter } from 'vue-router'
import { feedback } from '@/utils/feedback'
import { Plus, Search, ShieldCheck, UserRound } from 'lucide-vue-next'
import { useI18n } from 'vue-i18n'
import {
  getUserList, createUser, updateUser, deleteUser,
  resetUserPassword, approveUser, getRoleList
} from '@/api/auth'
import { useUserStore } from '@/stores/user'
import { passwordRule, revalidateErrors } from '@/utils/validators'

const { t, locale } = useI18n()
const router = useRouter()
const userStore = useUserStore()

const { run: readUsers, failed: userFailed, ready: usersReady, invalidate: invalidateUsers } = useReadState()
const { run: readRoles, failed: roleFailed, ready: rolesReady, invalidate: invalidateRoles } = useReadState()
const access = useAdminAccess(userStore, '/user', clearAccess)
const { denied } = access
const pendingRows = ref(new Set())
const userList = ref([])
const userTotal = ref(0)
const revisionRequired = ref(false)

// 服务端按 ObjectID 解析编号。保留原始显示名和提交编号，仅在查重时合并十六进制大小写。
function accountKey(id) {
  return typeof id === 'string' && /^[a-f0-9]{24}$/i.test(id) ? id.toLowerCase() : id
}

function indexAccounts(rows) {
  const byId = new Map()
  for (const row of rows) {
    const id = accountKey(row?.id)
    if (typeof id !== 'string' || !id || /\s/.test(id) || byId.has(id) ||
        typeof row.username !== 'string' || !row.username.trim()) return null
    if ((revisionRequired.value || Object.hasOwn(row, 'revision')) &&
        (typeof row.revision !== 'string' || !/^[0-9a-f]{64}$/.test(row.revision))) return null
    byId.set(id, row)
  }
  return byId
}
const usersById = computed(() => indexAccounts(userList.value))

function readAccountRows(response) {
  const rows = readList(response)
  // 仅旧服务可以省略版本。翻页、空列表或读取失败都不能使后续提交退回无版本模式。
  if (rows.some(row => Object.hasOwn(row, 'revision'))) revisionRequired.value = true
  if (!indexAccounts(rows)) throw new Error('Invalid user identity')
  return rows
}

function matchesCurrentAccount(target, checkAvatar = false) {
  const row = target && usersById.value?.get(accountKey(target.id))
  return !!row && sameAccount(row, target) && (!checkAvatar || (row.avatar ?? '') === (target.avatar ?? ''))
}

// 角色选项来自角色管理，自定义角色创建后立即可分配
const roleOptions = ref([])

// superadmin 为系统兜底角色，不在新建/编辑时开放选择
const assignableRoles = computed(() => roleOptions.value.filter(r =>
  r.name !== 'superadmin' && (r.name !== 'admin' || isSuperadminRow.value || userForm.value.status === 'enable')
))

// 同一显示名可对应不同角色。用当前语言的名称判断重名，选项值仍是原始角色键。
const roleLabels = computed(() => {
  const labels = new Map()
  const counts = new Map()
  for (const role of roleOptions.value) {
    const label = roleText(t, role) || role.name
    labels.set(role.name, label)
    counts.set(label, (counts.get(label) || 0) + 1)
  }
  for (const [name, label] of labels) {
    if (counts.get(label) > 1) labels.set(name, `${label} (${name})`)
  }
  return labels
})

function roleLabel(roleName) {
  return roleLabels.value.get(roleName) || roleText(t, { name: roleName }) || roleName || '-'
}

function isAdminRole(roleName) {
  if (roleName === 'admin' || roleName === 'superadmin') return true
  const hit = roleOptions.value.find(r => r.name === roleName)
  return !!hit?.isSuperadmin
}

// 搜索与分页
const searchKeyword = ref('')
const filterRole = ref('')
const currentPage = ref(1)
const pageSize = ref(10)

watch([searchKeyword, filterRole, pageSize], () => { currentPage.value = 1 })
watch([searchKeyword, filterRole, pageSize, currentPage], loadUserList)
const userDialogVisible = ref(false)
const userSubmitting = ref(false)
const userFormRef = ref()
const userFormVersion = ref(0)
const userForm = ref({ id: '', username: '', password: '', role: 'user', status: 'enable', avatar: '' })
const isSuperadminRow = ref(false)
const originalUser = ref(null)
const recovery = useAccountWriteRecovery({ access, form: userForm, key: 'username', locale, reload, lookup: lookupUsername })
const { blocked: writeBlocked, checking, message: recoveryMessage } = recovery
const staleUser = computed(() => {
  const old = originalUser.value
  if (!old) return userForm.value.id !== ''
  return userForm.value.id !== old.id || writeBlocked.value || (usersReady.value && !matchesCurrentAccount(old, true))
})
const { avatarUploading, invalidateUpload, clearAvatar, handleAvatarBeforeUpload, handleAvatarUpload } =
  useAvatarEditor(() => userDialogVisible.value && usersReady.value && rolesReady.value && !userSubmitting.value && !staleUser.value && access.active() ? userForm.value : null)
watch(userDialogVisible, open => {
  if (!open) {
    invalidateUpload()
    if (!userForm.value.id) userForm.value.password = ''
  }
}, { flush: 'sync' })

const userRules = computed(() => ({
  username: [{ required: true, whitespace: true, message: t('user.pleaseEnterUsername'), trigger: 'blur' }],
  password: [
    { required: true, message: t('user.pleaseEnterPassword'), trigger: 'blur' },
    passwordRule(locale)
  ],
  role: [{ required: true, message: t('user.pleaseSelectRole'), trigger: 'change' }],
  status: [{ required: true, message: t('user.pleaseSelectStatus'), trigger: 'change' }]
}))

// 重置密码相关
const resetPasswordVisible = ref(false)
const resetting = ref(false)
const resetFormRef = ref()
// 重开同一账号也要重建表单，重置校验提示和口令显示开关。
const resetFormVersion = ref(0)
const resetTarget = ref(null)
const staleReset = ref(false)

function accountSelector({ id, revision }) {
  return revision === undefined ? { id } : { id, revision }
}

function accountSnapshot(row) {
  return { ...accountSelector(row), username: row.username, role: row.role, status: row.status }
}

function sameAccount(row, target) {
  return row.id === target.id && row.revision === target.revision && row.username === target.username &&
    row.role === target.role && row.status === target.status
}
revalidateErrors(locale, userFormRef, resetFormRef)
const resetForm = ref({ id: '', oldPassword: '', newPassword: '', confirmPassword: '' })
const validateUser = useAdminValidation(userFormRef, userForm)
const validateReset = useAdminValidation(resetFormRef, resetForm)
function clearReset() {
  resetPasswordVisible.value = false
  resetForm.value = { id: '', oldPassword: '', newPassword: '', confirmPassword: '' }
}
function erasePasswords() {
  Object.assign(resetForm.value, { oldPassword: '', newPassword: '', confirmPassword: '' })
}
watch(resetPasswordVisible, open => {
  if (open) return
  erasePasswords()
  resetTarget.value = null
}, { flush: 'sync' })

// 一旦发现目标变化，恢复原列表也不能让之前的输入或待完成校验重新生效。
watch(() => {
  const target = resetTarget.value
  return target && usersReady.value && !matchesCurrentAccount(target)
}, changed => {
  if (changed) {
    staleReset.value = true
    erasePasswords()
  }
}, { flush: 'sync' })
const isResetSelf = computed(() => resetForm.value.id === userStore.userId)
const resetRules = computed(() => ({
  oldPassword: isResetSelf.value
    ? [{ required: true, message: t('user.pleaseEnterOldPassword'), trigger: 'blur' }]
    : [],
  newPassword: [
    { required: true, message: t('user.pleaseEnterNewPassword'), trigger: 'blur' },
    passwordRule(locale)
  ],
  confirmPassword: [
    { required: true, message: t('user.pleaseConfirmPassword'), trigger: 'blur' },
    {
      validator: (rule, value, callback) => {
        if (value !== resetForm.value.newPassword) {
          callback(new Error(t('user.passwordMismatch')))
        } else {
          callback()
        }
      },
      trigger: 'blur'
    }
  ]
}))

onMounted(reload)
usePageRefresh(reload)

function clearAccess() {
  recovery.clear()
  invalidateUsers()
  invalidateRoles()
  invalidateUpload()
  clearReset()
  resetting.value = false
  userSubmitting.value = false
  pendingRows.value.clear()
  userDialogVisible.value = false
  userForm.value = { id: '', username: '', password: '', role: '', status: '', avatar: '' }
  originalUser.value = null
  userList.value = []
  userTotal.value = 0
  roleOptions.value = []
  searchKeyword.value = ''
  filterRole.value = ''
}

function readAccounts(run, fetch, apply, clear) {
  return access.read(run, fetch, apply, () => {
    clear()
    clearReset()
  })
}

function reload() {
  if (!access.resume()) return false
  const roles = readAccounts(readRoles, () => getRoleList({}, { silentError: true }), res => {
    roleOptions.value = readList(res)
  }, () => { roleOptions.value = [] })
  return Promise.all([loadUserList(), roles])
}

function loadUserList() {
  if (denied.value) return false
  const query = { page: currentPage.value, pageSize: pageSize.value,
    search: searchKeyword.value.trim(), role: filterRole.value || '' }
  return readAccounts(readUsers, () => getUserList(query, { silentError: true }), res => {
    const rows = readAccountRows(res)
    if (!Number.isSafeInteger(res.total) || res.total < rows.length) throw new Error('Invalid user count')
    const last = Math.max(1, Math.ceil(res.total / query.pageSize))
    if (!rows.length && query.page > last) currentPage.value = last
    userList.value = rows.map(row => ({ ...row }))
    userTotal.value = res.total
    recovery.observe(userList.value)
  }, () => {
    userList.value = []
    userTotal.value = 0
  })
}

async function lookupUsername(name, current) {
  // The main list can be filtered or paginated. Do not infer absence from one partial page.
  const snapshot = userList.value
  if (snapshot.some(row => row.username === name)) return 'found'
  if (!filterRole.value && !searchKeyword.value.trim() && userTotal.value === snapshot.length) {
    return accountNameState(userList.value, 'username', name)
  }
  const seen = new Set()
  const limit = 100
  let total
  // Search also matches roles and partial names. Check every page, stopping
  // on a name match, a changed query or an inconsistent result set.
  for (let page = 1; current() && usersReady.value && userList.value === snapshot; page++) {
    const result = await getUserList({ page, pageSize: limit, search: name, role: '' }, { silentError: true })
    if (!successfulResponse(result)) throw result
    if (!current() || !usersReady.value || userList.value !== snapshot) return 'failed'
    const count = (result.data ?? result).total
    if (!Number.isSafeInteger(count) || (page > 1 && total !== count)) return 'failed'
    total = count
    const rows = readAccountRows(result)
    const state = accountNameState(rows, 'username', name)
    if (state !== 'absent') return state
    if (rows.length !== Math.min(limit, total - seen.size)) return 'failed'
    for (const row of rows) {
      if (seen.has(row.id)) return 'failed'
      seen.add(row.id)
    }
    if (seen.size === total) return 'absent'
  }
  return 'failed'
}

function showUserDialog(row = null) {
  if (!access.active() || userSubmitting.value || checking.value || !usersReady.value || !rolesReady.value) return
  if (row !== null && !matchesCurrentAccount(row, true)) return
  recovery.open()
  invalidateUpload()
  userFormVersion.value++
  isSuperadminRow.value = ['admin', 'superadmin'].includes(row?.role)
  if (row) {
    const { id, username, role, status, avatar = '' } = row
    userForm.value = { id, username, role, status, avatar }
  } else {
    userForm.value = { id: '', username: '', password: '', role: 'user', status: 'enable', avatar: '' }
  }
  originalUser.value = row ? { ...accountSnapshot(row), avatar: userForm.value.avatar } : null
  userDialogVisible.value = true
}

function showUserError(res, fallback, operation) {
  const code = responseCode(res)
  const msg = res?.code === 0 ? res.data?.msg : res?.msg
  if (code === 404 || code === 409) fallback = 'accountFeedback.accountChanged'
  if (code === 400) {
    if (msg === '用户名已存在') fallback = 'accountFeedback.usernameTaken'
    if (msg === '管理员账号状态不允许修改' || msg === '管理员账号角色不允许修改') fallback = 'user.adminStatusLockTip'
    if (msg === '头像地址无效') fallback = 'user.avatarUploadFailed'
    if (msg === '不能删除当前账号' || msg === 'admin 账号不允许删除') {
      feedback.error(locale.value === 'zh-CN' ? '无法删除当前账号或内置管理员账号。' : 'You cannot delete your own account or the built-in administrator.')
      return
    }
    if (msg === '不能删除最后一位有效管理员') {
      feedback.error(locale.value === 'zh-CN' ? '请至少保留一位可用的管理员。' : 'At least one active administrator is required.')
      return
    }
  }
  showSaveError(t, res, { fallback, operation })
}

async function handleUserSubmit() {
  const form = userForm.value
  const current = access.capture()
  const canSave = () => current() && !writeBlocked.value && !staleUser.value && usersReady.value && rolesReady.value && userDialogVisible.value &&
    form === userForm.value && !avatarUploading.value && !userSubmitting.value
  if (!canSave()) return
  return validateUser(() => {
    if (canSave()) return saveUser(form, current)
  })
}

async function saveUser(form, current) {
  userSubmitting.value = true
  try {
    const api = form.id ? updateUser : createUser
    const { username, role, status, avatar } = form
    const { loginRevision, loginSessionId, userId, token, role: originalRole } = userStore
    const { response: res, ok, conflict, uncertain } = await accountWrite(() => api({
      username: username.trim(), role, status, avatar,
      ...(form.id ? accountSelector(originalUser.value) : { password: form.password })
    }))
    // 本人的角色或状态可能已变更。即使离开页面也要先核验原登录，再决定是否回读列表。
    if (form.id && form.id === userId && ok) {
      if (userStore.loginRevision !== loginRevision || userStore.loginSessionId !== loginSessionId ||
          userStore.token !== token || userStore.userId !== userId || userStore.role !== originalRole ||
          !userStore.isCurrentLogin()) return
      const verified = await userStore.refreshProfile({ syncPermissions: true, afterAccountUpdate: true })
      if (verified !== true) {
        if (current()) access.revoke()
        return
      }
    }
    if (!current()) return
    if (ok) {
      feedback.success(t('common.operationSuccess'), 'user-save')
      userDialogVisible.value = false
      loadUserList()
    } else {
      showUserError(res, 'common.saveFailed', 'user-save')
      if (uncertain || (form.id && conflict)) await recovery.recover(username.trim())
    }
  } catch (error) {
    if (current()) showSaveError(t, error, { operation: 'user-save' })
  } finally {
    if (current()) userSubmitting.value = false
  }
}

function handleDeleteUser(row) {
  return confirmUserChange(row, false)
}

function handleApproveUser(row) {
  return confirmUserChange(row, true)
}

async function confirmUserChange(row, approve) {
  const current = access.capture()
  const ready = () => current() && usersReady.value && rolesReady.value && userList.value.includes(row) && matchesCurrentAccount(row)
  if (!ready() || pendingRows.value.has(row.id)) return
  const target = accountSnapshot(row)
  pendingRows.value.add(target.id)
  try {
    const confirmed = await access.confirm(() => ({
      message: t(approve ? 'userManagement.confirmApprove' : 'user.confirmDeleteUser', { username: target.username }),
      confirmText: t(approve ? 'userManagement.actions.approve' : 'common.delete'),
      type: approve ? 'success' : 'danger'
    }))
    if (!confirmed || !current()) return
    if (!ready() || !sameAccount(row, target)) {
      feedback.warning(t('accountFeedback.accountChanged'))
      return
    }
    const selector = accountSelector(target)
    const { response: res, ok, uncertain, conflict } = await accountWrite(() =>
      approve ? approveUser({ ...selector, status: 'enable' }) : deleteUser(selector))
    if (!current()) return
    if (ok) {
      feedback.success(t(approve ? 'common.operationSuccess' : 'common.deleteSuccess'))
      loadUserList()
    } else {
      showUserError(res, approve ? 'common.operationFailed' : 'common.deleteFailed')
      if (uncertain || conflict) await loadUserList()
    }
  } catch (error) {
    if (current()) showSaveError(t, error, { fallback: approve ? 'common.operationFailed' : 'common.deleteFailed' })
  } finally {
    if (current()) pendingRows.value.delete(target.id)
  }
}

function showResetPasswordDialog(row) {
  if (!access.active() || !usersReady.value || !rolesReady.value || resetting.value ||
      !userList.value.includes(row) || !matchesCurrentAccount(row)) return
  erasePasswords()
  resetFormVersion.value++
  staleReset.value = false
  resetTarget.value = accountSnapshot(row)
  resetForm.value = { id: row.id, oldPassword: '', newPassword: '', confirmPassword: '' }
  resetPasswordVisible.value = true
}

async function handleResetPassword() {
  const form = resetForm.value
  const current = access.capture()
  const canReset = () => current() && resetPasswordVisible.value && form === resetForm.value && !resetting.value &&
    usersReady.value && rolesReady.value && !staleReset.value && resetTarget.value?.id === form.id &&
    matchesCurrentAccount(resetTarget.value)
  if (!canReset()) return
  return validateReset(() => {
    if (canReset()) return resetPassword(form, current)
  })
}

async function resetPassword(form, current) {
  const target = resetTarget.value
  function handleConflict(result) {
    const code = responseCode(result)
    if (code !== 404 && !(target.revision && code === 409)) return false
    if (resetTarget.value === target) {
      staleReset.value = true
      erasePasswords()
    }
    return true
  }
  resetting.value = true
  try {
    const payload = {
      ...accountSelector(target),
      newPassword: form.newPassword
    }
    const self = isResetSelf.value
    if (self) payload.oldPassword = form.oldPassword
    const revision = userStore.loginRevision
    const session = userStore.loginSessionId
    const res = await resetUserPassword(payload)
    const ok = accountWriteSucceeded(res)
    // 同一会话的本人改密即使页面已关闭也要退出，旧请求绝不能注销下一轮登录。
    if (self && ok && userStore.loginRevision === revision &&
        userStore.loginSessionId === session && form.id === userStore.userId && userStore.isCurrentLogin()) {
      const notify = current()
      userStore.logout()
      if (notify) feedback.success(t('profile.passwordChanged'))
      router.push('/login')
      return
    }
    if (!current()) return
    if (ok) {
      feedback.success(t('user.passwordResetSuccess'), 'password-reset')
      resetPasswordVisible.value = false
      if (!self && target.revision) await loadUserList()
    } else if (handleConflict(res)) {
      await loadUserList()
    } else {
      feedback.error(t(responseCode(res) === 403 ? 'error.forbidden' : 'user.passwordResetFailed'), 'password-reset')
    }
  } catch (error) {
    if (!current()) return
    if (handleConflict(error)) await loadUserList()
    else showSaveError(t, error, { fallback: 'user.passwordResetFailed', operation: 'password-reset' })
  } finally {
    if (current()) resetting.value = false
  }
}
</script>

<style scoped lang="scss">
@use './lists' as lists;
@include lists.management;

.user-name, .role-name, .user-status {
  display: flex;
  align-items: center;
  gap: 10px;
  word-break: normal;
  overflow-wrap: anywhere;
}
.user-name strong { font-weight: 550; color: var(--ui-text); }
.user-name .account-avatar, .role-name svg { flex-shrink: 0; }
.role-name { gap: 6px; }
.role-name svg { color: var(--ui-muted); }
.user-status { gap: 7px; }
.user-status::before {
  content: '';
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: var(--ui-muted);
}
.user-status[data-status=enable]::before { background: #18aa73; }
.user-status[data-status=pending]::before { background: #e4a833; }

.reset-target {
  display: flex;
  align-items: baseline;
  gap: 12px;
  margin: 0 0 16px;
  line-height: 1.5;
  span { color: var(--ui-muted); flex-shrink: 0; }
  bdi { overflow-wrap: anywhere; font-weight: 600; }
}

// 同名角色的完整标识在筛选、编辑和选中后都要可见。不要改变其他下拉框。
:global(.account-role-popper .el-select-dropdown .el-select-dropdown__item) {
  height: auto;
  min-height: 32px;
  padding-block: 6px;
  line-height: 1.5;
  white-space: normal;
  word-break: normal;
  overflow-wrap: anywhere;
}
.account-role-select {
  :deep(.el-select__selection) {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
  }
  :deep(.el-select__selected-item) {
    grid-area: 1 / 1;
    min-width: 0;
  }
  :deep(.el-select__placeholder) {
    position: static;
    transform: none;
    white-space: normal;
    word-break: normal;
    overflow-wrap: anywhere;
    padding-block: 4px;
    line-height: 1.5;
  }
}
.role-option-name {
  display: block;
  font-size: 12px;
  color: var(--el-text-color-secondary);
}

/* 用户头像上传 */
.avatar-updater {
  display: flex;
  align-items: center;
  gap: 12px;
  flex-wrap: wrap;
}

.avatar-updater .avatar-upload-btn {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 4px;
}

.avatar-tip {
  line-height: 1.5;
  font-size: 12px;
  color: var(--el-text-color-secondary);
}

.form-tip {
  font-size: 12px;
  color: var(--el-text-color-secondary);
  margin-top: 4px;
}
</style>
