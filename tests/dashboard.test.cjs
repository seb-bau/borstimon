const test = require('node:test')
const assert = require('node:assert/strict')
const {readFileSync} = require('node:fs')
const {join} = require('node:path')
const vm = require('node:vm')

const ui = vm.createContext({})
for (const file of ['snmp.js','dashboard.js']) {
  vm.runInContext(readFileSync(join(__dirname,'../prototype',file),'utf8'),ui)
}

test('Dashboard, direkte Sensorlinks und Statusfilter',() => {
  assert.equal(ui.getRoute('').page,'dashboard')
  assert.equal(ui.getRoute('#7').id,7)
  assert.equal(ui.getRoute('#7/ping').sensor,'ping')
  assert.equal(ui.getRoute('#7/12').sensor,12)
  assert.equal(ui.getRoute('#sensors/failed').filter,'failed')
  assert.equal(ui.getRoute('#__proto__').page,'dashboard')
})

test('Der Baum zählt Untergruppen und lässt die Gruppennamen unverändert',() => {
  const child = {group:'Büro/Web/Linux'}
  const tree = ui.groupTree([{group:'Büro'},child,{group:'Büro/Web'},{group:'Büro 2/Web'}])
  const office = tree.children.get('Büro')
  assert.equal(office.count,3)
  assert.equal(office.items.length,1)
  const linux = office.children.get('Web').children.get('Linux')
  assert.equal(linux.path,child.group)
  assert.equal(linux.items[0],child)
})

test('Abhängige und pausierte Sensoren erscheinen jeweils nur einmal',() => {
  ui.state = item => item.paused ? 'paused' : 'failed'
  const rows = ui.rowsOf([{interval:60,blocker:1,sensors:[{kind:'cpu'},{kind:'ram',paused:true}]},{sensors:[{kind:'disk'}]}])
  const counts = ui.countsOf(rows)
  assert.equal(counts.blocked,2)
  assert.equal(counts.paused,1)
  assert.equal(counts.failed,1)
})

test('Kurzverläufe zeigen getrennte Kanäle, Lücken und einzelne Werte',() => {
  const samples = [[0,1,4],[60000,1,6],[120000,null,null],[180000,1,null],[900000,3,null]]
  const graph = ui.sparkPaths(samples,900000,60)
  assert.equal((graph.match(/vector-effect/g) || []).length,2)
  assert.equal((graph.match(/circle/g) || []).length,2)
  assert.ok(!graph.includes('NaN'))
  assert.equal(ui.sparkPaths([],900000,60),'')
  assert.equal(ui.sparkPaths([[0,null,null]],0,60),'')
})
