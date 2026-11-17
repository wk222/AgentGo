const test = require('node:test')
const assert = require('node:assert/strict')
const { loadTs } = require('./load-ts.cjs')

const { crashWhen, hostName, systemText, versionReport } = loadTs('src/models/aboutModel.ts')

const info = (extra = {}) => ({ version: '0.4.2', go_version: 'go1.24', os: 'windows', os_version: '10.0.26300', arch: 'amd64', host: 'desktop', data_dir: 'C:\\Users\\a\\AppData\\Roaming\\Mate', ...extra })

test('the run mode is named in words, and an odd one is shown as it is', () => {
  assert.equal(hostName('desktop'), '桌面版')
  assert.equal(hostName('web'), '浏览器版')
  assert.equal(hostName('kiosk'), 'kiosk')
  assert.equal(hostName(''), '未知')
  assert.equal(hostName(undefined), '未知')
})

test('the system line names the OS and leaves out what is not known', () => {
  assert.equal(systemText(info()), 'Windows · 10.0.26300 · amd64')
  assert.equal(systemText(info({ os_version: '' })), 'Windows · amd64')
  assert.equal(systemText(info({ os: 'darwin', os_version: '14.5' })), 'macOS · 14.5 · amd64')
  assert.equal(systemText(info({ os: 'plan9', os_version: undefined, arch: '' })), 'plan9')
})

test('a crash time is shown as a date and minute, and nonsense says so', () => {
  assert.equal(crashWhen(new Date(2026, 10, 18, 9, 5).toISOString()), '2026-11-18 09:05')
  assert.equal(crashWhen('not a time'), '时间未知')
  assert.equal(crashWhen(''), '时间未知')
})

test('the report to paste has the product, version, run mode, system and data folder', () => {
  const text = versionReport(info(), 'Mate')
  const lines = text.split('\n')
  assert.equal(lines[0], 'Mate 0.4.2')
  assert.ok(lines.includes('运行方式：桌面版'))
  assert.ok(lines.some(l => l.startsWith('系统：Windows')))
  assert.ok(lines.includes('数据文件夹：C:\\Users\\a\\AppData\\Roaming\\Mate'))
  assert.ok(!versionReport(info({ data_dir: '' }), 'Mate').includes('数据文件夹'))
})
