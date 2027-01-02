const test = require('node:test')
const assert = require('node:assert/strict')
const {readFileSync} = require('node:fs')
const {join} = require('node:path')
const vm = require('node:vm')

const ui = vm.createContext({})
vm.runInContext(readFileSync(join(__dirname,'../prototype/reports.js'),'utf8'),ui)

test('Berichte verwenden Berliner Kalendertage und abgeschlossene Vorperioden',() => {
  assert.equal(ui.reportDay(new Date('2027-01-01T23:30:00Z')),'2027-01-02')
  assert.deepEqual([...ui.reportRange('week','2027-01-03')],['2026-12-21','2026-12-27'])
  assert.deepEqual([...ui.reportRange('month','2024-03-15')],['2024-02-01','2024-02-29'])
  assert.deepEqual([...ui.reportRange('7','2027-01-01')],['2026-12-26','2027-01-01'])
})

test('Unbekannte Verfügbarkeit bleibt von einem Ausfall unterscheidbar',() => {
  assert.equal(ui.reportRate(null),'—')
  assert.equal(ui.reportRate(0),'0 %')
  assert.equal(ui.reportCoverage({Up:10,Down:10,Unknown:20}),50)
  assert.equal(ui.reportDuration(360120),'100:02:00')
})
