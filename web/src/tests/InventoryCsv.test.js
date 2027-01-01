import { describe, expect, test } from 'vitest'
import { csvCell, inventoryCsvBlob, inventoryRowCsv } from '@/components/asset/inventoryCsv'

describe('台账 CSV 编码', () => {
  test.each(['=1', '+2', '-3', '@四', '  =1', '\uFEFF\u200b+1', '\u3000＠五', '＝1', '＋2', '－3', '−4'])(
    '公式样式的值保存为文本 %j', value => expect(csvCell(value)).toBe("'" + value)
  )

  test('保留合法文字和引号，处理制表、回车和分隔符', () => {
    expect(csvCell('中文 🌍')).toBe('中文 🌍')
    expect(csvCell('x\ry')).toBe('"x\ry"')
    expect(csvCell('a;b')).toBe('"a;b"')
    expect(csvCell('a,"b"')).toBe('"a,""b"""')
    for (const value of ['\rx', '\n@x', '\tb', ' \t+2', '=1,2']) expect(csvCell(value)).toBe('"\'' + value + '"')
  })

  test('表头、汇总数组和多行值使用一致的编码及公式处理', async () => {
    const row = inventoryRowCsv({
      host: '例子.example', port: 443, title: '标题\r\n"样例"', technologies: ['=1', '2'], labels: ['@标签'],
    })
    const blob = inventoryCsvBlob(['=主机', '端口'], [row])
    expect(blob.type).toContain('text/csv')
    const csv = new TextDecoder('utf-8', { fatal: true, ignoreBOM: true }).decode(await blob.arrayBuffer())
    expect(csv).toBe(`\uFEFF'=主机,端口\r\n例子.example,443,,,,"标题\r\n""样例""",'=1 2,'@标签,,,\r\n`)
  })

  test.each(['a\u0000b', '\ud800', '\udfff', { text: 'object' }])('拒绝无法无损保存的字段 %j', value => {
    expect(() => csvCell(value)).toThrow()
  })
})
