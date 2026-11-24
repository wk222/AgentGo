const test = require('node:test')
const assert = require('node:assert/strict')
const { loadTs } = require('./load-ts.cjs')

const { suggestCommandPrefix, patternFromApproval } = loadTs('../../../frontend/src/features/chat/approvalPattern.ts')

// Same table as governance/pattern_rules_test.go (TestSuggestCommandPrefix).
const cases = [
  ['git status', 'git status'], ['git status --porcelain', 'git status'], ['git push origin main', 'git push'],
  ['npm install left-pad', 'npm install'], ['dir', 'dir'], ['ls -la src', 'ls'],
  ['git', ''], ['git -c core.pager=x log', ''], ['go run main.go', ''], ['npm exec evil', ''], ['npm init foo', ''],
  ['git init', 'git init'], ['rm -rf x', ''], ['python script.py', ''], ['powershell -c whoami', ''], ["bash -c 'ls'", ''],
  ['git status; rm -rf x', ''], ['git status && git push', ''], ['echo $(whoami)', ''], ['echo hi > a.txt', ''],
  ['echo %PATH%', ''], ['', ''],
]

test('the rule prefix shown on the approval card matches the engine', () => {
  for (const [cmd, want] of cases) assert.equal(suggestCommandPrefix(cmd), want, JSON.stringify(cmd))
})

test('only shell calls with a readable command offer a rule', () => {
  assert.equal(patternFromApproval('execute_bash', '{"command":"git status -sb"}'), 'git status')
  assert.equal(patternFromApproval('write_file', '{"command":"git status"}'), '')
  assert.equal(patternFromApproval('execute_bash', 'not json'), '')
  assert.equal(patternFromApproval('execute_bash', undefined), '')
})
