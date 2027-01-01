import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { createPinia } from 'pinia'
import ElementPlus, { ElMessageBox } from 'element-plus'
import { feedback } from '@/utils/feedback'
import zh from '@/i18n/locales/zh-CN.json'
import en from '@/i18n/locales/en-US.json'
import request from '@/api/request'
import Worker from '@/views/Worker.vue'

vi.mock('@/api/request', () => ({ default: { post: vi.fn() } }))

const initial = {
  code: 0, serverAddr: 'local.test:8888', installKey: 'private-original', mongoUri: 'mongodb://local.test/db',
  redisAddr: 'local.test:6379', redisPassword: 'private-redis', commands: { internal: 'private-command' }
}
const failed = { code: 503, msg: 'private-error' }
let page, read, rotate

beforeEach(async () => {
  vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }))
  vi.spyOn(feedback, 'success').mockImplementation(() => {})
  vi.spyOn(feedback, 'error').mockImplementation(() => {})
  vi.spyOn(ElMessageBox, 'confirm').mockResolvedValue('confirm')
  read = vi.fn().mockResolvedValue(initial)
  rotate = vi.fn().mockResolvedValue({ code: 0, installKey: 'private-new' })
  request.post.mockImplementation(path => {
    if (path === '/worker/list') return Promise.resolve({ code: 0, list: [] })
    if (path === '/worker/install/command') return read()
    if (path === '/worker/install/refresh') return rotate()
    throw new Error('unexpected request')
  })
  const i18n = createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zh, 'en-US': en } })
  page = mount(Worker, { global: {
    plugins: [ElementPlus, createPinia(), i18n],
    stubs: { AppDrawer: { props: ['modelValue'], template: '<div v-if="modelValue"><slot/><slot name="footer"/></div>' } }
  } })
  await flushPromises()
})

afterEach(() => {
  page?.unmount()
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

function noCredentials() {
  expect(page.find('.command-box').exists()).toBe(false)
  expect(page.text()).not.toContain('private-')
  expect(JSON.stringify(page.vm.installInfo)).not.toContain('private-')
  expect(feedback.success).not.toHaveBeenCalled()
  expect(feedback.error).not.toHaveBeenCalled()
}

test.each(['zh-CN', 'en-US'])('更新风险提醒不再提供会丢失原配置的快捷操作 %s', async locale => {
  await page.vm.openInstallDialog()
  page.vm.$i18n.locale = locale
  await flushPromises()
  const warning = page.get('.update-risk')
  expect(warning.text()).toMatch(locale === 'zh-CN' ? /新终端.*丢失.*配置/ : /new terminal.*lose.*settings/i)
  expect(warning.element.parentElement.querySelector('button, code, a')).toBeNull()
  // Derive the forbidden operation from the rendered UI. A removed or
  // renamed component variable must not turn this into a vacuous check.
  expect(page.get('.install-dialog').text()).not.toMatch(/docker(?:\s+|-)compose\b[^&]*\bpull\b\s*&&\s*docker(?:\s+|-)compose\b[^&]*\bup\b/i)
  expect(rotate).not.toHaveBeenCalled()
})

test.each(['zh-CN', 'en-US'])('配置不完整时不能承诺一键成功 %s', async locale => {
  await page.vm.openInstallDialog()
  page.vm.$i18n.locale = locale
  await flushPromises()
  const dialog = page.get('.install-dialog')
  expect(dialog.get('.el-alert--warning').text()).toMatch(locale === 'zh-CN' ? /遗漏.*配置.*失败/ : /omit.*settings.*fail/i)
  expect(/一键|无需关心|one.click|one.key|no need to worry/i.test(dialog.text())).toBe(false)
  const titles = dialog.findAll('.command-title').map(item => item.text())
  expect(titles.some(title => /推荐|recommended/i.test(title))).toBe(false)
})

test.each(['zh-CN', 'en-US'])('Windows 完成提示不能证明操作成功 %s', async locale => {
  await page.vm.openInstallDialog()
  page.vm.$i18n.locale = locale
  for (const tab of ['windows', 'cmd']) {
    page.vm.installOsTab = tab
    await flushPromises()
    const warning = page.get('.windows-risk')
    expect(warning.isVisible()).toBe(true)
    expect(warning.text()).toMatch(locale === 'zh-CN' ? /Windows.*完成.*不能.*成功/ : /Windows.*completion.*does not.*success/i)
  }
})

test.each([['zh-CN', zh], ['en-US', en]])('默认值列区分无默认值和动态名称 %s', async (locale, messages) => {
  await page.vm.openInstallDialog()
  page.vm.$i18n.locale = locale
  await flushPromises()
  const table = page.get('.el-collapse .el-table')
  expect(table.get('thead').text()).toContain(messages.worker.defaultValue)
  const rows = table.findAll('tbody tr').map(row => row.findAll('td').map(cell => cell.text()))
  const defaults = new Map(rows.map(([field, , value]) => [field, value]))
  for (const field of ['CSCAN_SERVER', 'CSCAN_KEY', 'CSCAN_MONGO_URI', 'CSCAN_REDIS_ADDR']) {
    expect(defaults.get(field)).toBe(messages.common.none)
  }
  expect(defaults.get('CSCAN_NAME')).toMatch(locale === 'zh-CN' ? /自动生成/ : /auto.generated/i)
  expect(defaults.get('CSCAN_NAME')).not.toContain('cscan-probe')
  expect(rotate).not.toHaveBeenCalled()
})

// The worker refuses plaintext http unless CSCAN_ALLOW_PLAINTEXT=1; every command the
// page hands out for a plaintext address must carry it in that shell's syntax.
test('明文地址的每个启动命令都带 CSCAN_ALLOW_PLAINTEXT 放行', async () => {
  await page.vm.openInstallDialog()
  await flushPromises()
  const vm = page.vm
  expect(vm.psStartCmd).toContain('$env:CSCAN_ALLOW_PLAINTEXT="1"; powershell')
  expect(vm.linuxStartCmd).toContain('CSCAN_KEY=private-original CSCAN_ALLOW_PLAINTEXT=1 bash worker-tune.sh')
  expect(vm.cmdStartCmd).toContain('set "CSCAN_SERVER=http://local.test:8888" && set "CSCAN_KEY=private-original" && set "CSCAN_ALLOW_PLAINTEXT=1" && powershell')
  expect(vm.distributedEnvText).toContain('CSCAN_ALLOW_PLAINTEXT=1\nCSCAN_MONGO_URI=')
  expect(vm.dockerComposeCmd).toContain('CSCAN_KEY=private-original CSCAN_ALLOW_PLAINTEXT=1 CSCAN_MONGO_URI=')
  expect(vm.dockerRunCmd).toContain('-e CSCAN_KEY=private-original -e CSCAN_ALLOW_PLAINTEXT=1 -e CSCAN_MONGO_URI=')
  const rows = page.get('.el-collapse .el-table').findAll('tbody tr').map(row => row.findAll('td')[0].text())
  expect(rows).toContain('CSCAN_ALLOW_PLAINTEXT')
})

test('API 经 TLS 提供时命令不出现放行变量', async () => {
  read.mockResolvedValue({ ...initial, allowPlaintext: false })
  await page.vm.openInstallDialog()
  await flushPromises()
  const vm = page.vm
  for (const cmd of [vm.psStartCmd, vm.linuxStartCmd, vm.cmdStartCmd, vm.distributedEnvText, vm.dockerComposeCmd, vm.dockerRunCmd]) {
    expect(cmd).not.toContain('CSCAN_ALLOW_PLAINTEXT')
  }
  expect(vm.linuxStartCmd).toBe('CSCAN_SERVER=http://local.test:8888 CSCAN_KEY=private-original bash worker-tune.sh')
  const rows = page.get('.el-collapse .el-table').findAll('tbody tr').map(row => row.findAll('td')[0].text())
  expect(rows).not.toContain('CSCAN_ALLOW_PLAINTEXT')
})

test.each([
  ['storage', failed], ['key', { ...initial, installKey: '' }], ['address', { ...initial, serverAddr: null }],
  ['mongo', { ...initial, mongoUri: ' ' }], ['redis', { ...initial, redisAddr: undefined }],
  ['network', new Error('private-network')]
])('重新获取失败时不显示旧凭据，重试只读配置 %s', async (_, reply) => {
  await page.vm.openInstallDialog()
  expect(page.get('.key-display').text()).toContain(initial.installKey)
  page.vm.installDialogVisible = false
  await flushPromises()
  if (reply instanceof Error) read.mockRejectedValueOnce(reply)
  else read.mockResolvedValueOnce(reply)
  await page.vm.openInstallDialog()
  noCredentials()
  expect(page.get('.read-failure').text()).toContain(zh.worker.getInstallCommandFailed)
  await page.get('.read-failure button').trigger('click')
  await flushPromises()
  expect(page.get('.key-display').text()).toContain(initial.installKey)
  expect(rotate).not.toHaveBeenCalled()
})

test.each(['rejected', 'missing', 'network', 'readFailed', 'stale'])('刷新失败或回读不一致时不报成功 %s', async scenario => {
  await page.vm.openInstallDialog()
  if (scenario === 'rejected') rotate.mockResolvedValueOnce(failed)
  if (scenario === 'network') rotate.mockRejectedValueOnce(new Error('private-network'))
  if (scenario === 'missing') rotate.mockResolvedValueOnce({ code: 0 })
  if (scenario === 'readFailed') read.mockResolvedValueOnce(failed)
  await page.vm.refreshInstallKey()
  noCredentials()
  expect(page.get('.read-failure').text()).toContain(zh.worker.refreshFailed)
  await page.get('.read-failure button').trigger('click')
  await flushPromises()
  expect(rotate).toHaveBeenCalledTimes(1)
  expect(page.get('.key-display').text()).toContain(initial.installKey)
})

test('关闭后清空凭据，过期请求不能覆盖下一次读取', async () => {
  const delayed = Promise.withResolvers()
  read.mockReturnValueOnce(delayed.promise)
  const loading = page.vm.openInstallDialog()
  await flushPromises()
  noCredentials()
  page.vm.installDialogVisible = false
  read.mockResolvedValueOnce({ ...initial, installKey: 'private-current' })
  await page.vm.openInstallDialog()
  delayed.resolve(initial)
  await loading
  expect(page.get('.key-display').text()).toContain('private-current')
  page.vm.installDialogVisible = false
  await flushPromises()
  noCredentials()
})

test('密钥变更后等回读一致才提示一次成功', async () => {
  await page.vm.openInstallDialog()
  const delayed = Promise.withResolvers()
  read.mockReturnValueOnce(delayed.promise)
  const pending = page.vm.refreshInstallKey()
  await flushPromises()
  noCredentials()
  delayed.resolve({ ...initial, installKey: 'private-new' })
  await pending
  expect(page.get('.key-display').text()).toContain('private-new')
  expect(feedback.success).toHaveBeenCalledExactlyOnceWith(zh.worker.installKeyRefreshed)
})

test.each(['confirm', 'write'])('关闭时取消未返回的刷新反馈 %s', async stage => {
  await page.vm.openInstallDialog()
  const delayed = Promise.withResolvers()
  if (stage === 'confirm') ElMessageBox.confirm.mockReturnValueOnce(delayed.promise)
  else rotate.mockReturnValueOnce(delayed.promise)
  const pending = page.vm.refreshInstallKey()
  await flushPromises()
  page.vm.installDialogVisible = false
  await flushPromises()
  delayed.resolve({ code: 0, installKey: 'private-late' })
  await pending
  noCredentials()
  expect(read).toHaveBeenCalledTimes(1)
  expect(rotate).toHaveBeenCalledTimes(stage === 'confirm' ? 0 : 1)
})

test.each(['reject', 'throw', 'fallback', 'denied', 'copied', 'close', 'reopen', 'refresh', 'late-success', 'NotAllowedError', 'SecurityError'])(
  '复制安装凭据不在页面残留，不回显旧窗口结果 %s', async scenario => {
    const savedClipboard = Object.getOwnPropertyDescriptor(navigator, 'clipboard')
    const savedCommand = Object.getOwnPropertyDescriptor(document, 'execCommand')
    const log = vi.spyOn(console, 'error').mockImplementation(() => {})
    const gate = Promise.withResolvers()
    const writeText = vi.fn(() => {
      if (scenario === 'throw') throw new Error('private-clipboard')
      return gate.promise
    })
    let temporary
    const fallback = vi.fn(() => {
      temporary = document.activeElement
      if (scenario === 'reject' || scenario === 'throw') throw new Error('private-fallback')
      return scenario !== 'denied'
    })
    const stub = (object, name, value) => Object.defineProperty(object, name, { configurable: true, value })
    stub(navigator, 'clipboard', scenario === 'fallback' ? undefined : { writeText })
    stub(document, 'execCommand', fallback)
    try {
      await page.vm.openInstallDialog()
      const pending = page.vm.copyToClipboard(initial.installKey)
      const stale = ['close', 'reopen', 'refresh', 'late-success'].includes(scenario)
      const blocked = ['NotAllowedError', 'SecurityError'].includes(scenario)
      if (stale) {
        if (scenario !== 'refresh') page.vm.installDialogVisible = false
        if (scenario === 'reopen' || scenario === 'refresh') await page.vm.openInstallDialog()
      }
      if (scenario === 'copied' || scenario === 'late-success') gate.resolve()
      else if (blocked) gate.reject(new DOMException('private-rejected', scenario))
      else if (writeText.mock.calls.length && scenario !== 'throw') gate.reject(new Error('private-error'))
      await pending
      await flushPromises()
      expect(fallback).toHaveBeenCalledTimes(stale || blocked || scenario === 'copied' ? 0 : 1)
      if (temporary) {
        expect(temporary.isConnected).toBe(false)
        expect(temporary.value).toBe('')
      }
      expect(log).not.toHaveBeenCalled()
      if (stale) {
        expect(page.vm.clipboard.has('copy')).toBe(false)
        expect(feedback.success).not.toHaveBeenCalled()
        expect(feedback.error).not.toHaveBeenCalled()
      } else if (['copied', 'fallback'].includes(scenario)) {
        expect(page.vm.clipboard.has('copy')).toBe(true)
        expect(feedback.success).not.toHaveBeenCalled()
        expect(feedback.error).not.toHaveBeenCalled()
      } else {
        expect(feedback.error).toHaveBeenCalledExactlyOnceWith(zh.feedback.copyFailed, 'clipboard')
        expect(feedback.success).not.toHaveBeenCalled()
      }
    } finally {
      if (temporary?.tagName === 'TEXTAREA') temporary.remove()
      if (savedClipboard) Object.defineProperty(navigator, 'clipboard', savedClipboard)
      else delete navigator.clipboard
      if (savedCommand) Object.defineProperty(document, 'execCommand', savedCommand)
      else delete document.execCommand
    }
  }
)
