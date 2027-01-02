const test = require('node:test')
const assert = require('node:assert/strict')
const {readFileSync} = require('node:fs')
const {join} = require('node:path')
const vm = require('node:vm')

const ui = vm.createContext({})
for (const file of ['alerts.js','dashboard.js','snmp.js']) {
  vm.runInContext(readFileSync(join(__dirname,'../prototype',file),'utf8'),ui)
}
const live = readFileSync(join(__dirname,'../prototype/live.js'),'utf8')
vm.runInContext(live.slice(live.indexOf('function state('),live.indexOf('function format(')),ui)

test('Zeitplan zeigt Starttage, Folgetag und Zeitzone',() => {
  const plan = {days:[1,5],starts:1320,ends:365,zone:'Europe/Berlin'}
  assert.equal(ui.scheduleText(plan),'Mo, Fr · 22:00–06:05 (Folgetag) · Europe/Berlin')
  assert.equal(ui.scheduleText({...plan,starts:365}),'Mo, Fr · ganztägig · Europe/Berlin')
})

test('Zeitplanpause hat Vorrang vor altem Messwert und Abhängigkeit',() => {
  const device = {interval:60,scheduledOff:true,at:'2027-01-01',alarm:2,stale:true,blocker:3,
    sensors:[{kind:'cpu',interval:30,scheduledOff:true}]}
  assert.equal(ui.deviceState(device),'paused')
  assert.equal(ui.countsOf(ui.rowsOf([device])).paused,2)
  assert.equal(ui.state({...device,scheduledOff:false}),'stale')
})
