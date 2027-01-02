const test = require('node:test')
const assert = require('node:assert/strict')
const {readFileSync} = require('node:fs')
const {join} = require('node:path')
const vm = require('node:vm')
const ui = vm.createContext({})
vm.runInContext(readFileSync(join(__dirname,'../prototype/system.js'),'utf8'),ui)

test('Systemverlauf lässt fehlende Messungen und Zeitlücken offen',() => {
  const values = [5,10,null,20,30].map((cpu,index) => ({cpu,at:new Date(index === 4 ? 40000 : index*5000).toISOString()}))
  const line = ui.systemLine(values,'cpu')
  assert.equal(line.match(/M/g).length,3)
  assert.equal(line.match(/L/g).length,1)
  assert.equal(ui.systemLine(values,'memory'),'')
  assert.equal(ui.systemLine([],'cpu'),'')
})

test('Unbekannte Zeitpunkte zeigen kein erfundenes Datum',() => {
  assert.equal(ui.systemDate(null),'Ausstehend')
  assert.equal(ui.systemDate('0001-01-01T00:00:00Z'),'Ausstehend')
})
