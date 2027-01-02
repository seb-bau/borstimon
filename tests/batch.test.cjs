const test = require('node:test')
const assert = require('node:assert/strict')
const {readFileSync} = require('node:fs')
const {join} = require('node:path')
const vm = require('node:vm')

const ui = vm.createContext({})
vm.runInContext(readFileSync(join(__dirname,'../prototype/batch.js'),'utf8'),ui)

test('CSV exportiert nur die drei Gerätespalten mit UTF-8-Kennung und maskierten Anführungszeichen',() => {
  const csv = ui.inventoryCSV([{name:'Gerät "West"; 1',address:'::1',group:'Büro',sensors:[{target:'intern'}],community:'privat'}])
  assert.equal(csv,'\ufeffName;Adresse;Gruppe\r\n"Gerät ""West""; 1";"::1";"Büro"\r\n')
})

test('Tabellenprogramme erhalten mögliche Formeln als Text',() => {
  for (const prefix of ['=','+','-','@','\t=','  +']) {
    const value = prefix + '1'
    const csv = ui.inventoryCSV([{name:value,address:'example.test',group:value}])
    assert.equal(csv.split('\r\n')[1],`"'${value}";"example.test";"'${value}"`)
  }
})

test('Beim Verschieben zählen nur vollständig verlassene Gruppen, auch bei Teilgruppen',() => {
  const devices = ['Büro','Büro','Büro/Ost','Server','Server'].map((group,id) => ({id,group}))
  assert.deepEqual(Array.from(ui.emptyGroups(devices.slice(0,4),devices,'Büro/Ost')),['Büro'])
  assert.deepEqual(Array.from(ui.emptyGroups(devices.slice(1,4),devices,'Büro/Ost')),[])
  assert.deepEqual(Array.from(ui.emptyGroups(devices,devices,'Neu')),['Büro','Büro/Ost','Server'])
})
