import { ref } from 'vue'

export const datasets = {
  portal: ['客户门户', 'Customer portal', 24, 2],
  docs: ['文档站点', 'Documentation', 18, 0],
  partners: ['供应商平台', 'Vendor workspace', 36, 1],
  staging: ['预发布环境', 'Staging environment', 12, 0],
  staff: ['员工服务中心', 'Staff portal', 48, 3],
  dev: ['研发平台', 'Development', 25, 0],
  apps: ['业务系统', 'Business applications', 32, 0]
}

function seed() {
  const now = Date.now()
  return [
    ['客户门户资产盘点', 'Customer portal inventory', 'portal', 'running', 68, 6],
    ['文档站点变更复核', 'Docs site review', 'docs', 'done', 100, 13],
    ['供应商平台月度巡检', 'Monthly vendor review', 'partners', 'running', 84, 23],
    ['预发布环境核对', 'Staging environment review', 'staging', 'paused', 42, 38],
    ['员工服务中心周检', 'Staff portal review', 'staff', 'done', 100, 53],
    ['研发平台资产复核', 'Development inventory', 'dev', 'done', 100, 68],
    ['业务系统例行巡检', 'Business applications review', 'apps', 'done', 100, 78],
    ['文档站点月报', 'Documentation summary', 'docs', 'done', 100, 2880],
    ['客户门户上月复核', 'Previous portal review', 'portal', 'done', 100, 4320]
  ].map(([name, enName, dataset, status, progress, age], i) => {
    const created = now - age * 60000
    return {
      id: 'sample-' + (1009 - i),
      name,
      enName,
      dataset,
      status,
      progress,
      created,
      started: created + 8000,
      ended: status === 'done' ? created + 427000 : null,
      archived: i > 6,
      priority: i % 3 === 0 ? 'high' : 'normal'
    }
  })
}

export const tasks = ref(seed())
