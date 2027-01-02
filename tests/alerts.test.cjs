const test = require('node:test')
const assert = require('node:assert/strict')
const {readFileSync} = require('node:fs')
const {join} = require('node:path')
const vm = require('node:vm')

const ui = vm.createContext({})
for (const file of ['alerts.js','channels.js','dashboard.js','snmp.js']) {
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

test('Protokoll unterscheidet SMTP, Erinnerungen und Eskalationen',() => {
  const item = {delivery:'sent',channel_id:5,channel_name:'Bereitschaft'}
  assert.equal(ui.deliveryInfo({...item,notice:'reminder'}),'Erinnerung · Bereitschaft · Vom Dienst angenommen')
  assert.equal(ui.deliveryInfo({...item,notice:'escalation',stage:2,delivery:'pending'}),'Eskalationsstufe 2 · Bereitschaft · Versand ausstehend')
  assert.equal(ui.deliveryInfo({channel_id:0,delivery:'sent',channel_name:'E-Mail'}),'E-Mail · An SMTP übergeben')
})

test('Sofortige Ziele und spätere Empfänger bleiben getrennt',() => {
  const fields = {
    directChannels:{querySelectorAll:() => [{value:'2'}]},
    noticeOptions:{closest:() => ({elements:{recipients:{value:''}}})},
    noticeStages:{querySelectorAll:() => [{
      querySelector:selector => ({value:selector === '.stageMinutes' ? '15' : ' ops@example.test '}),
      querySelectorAll:() => [{value:'3'},{value:'4'}]
    }]}
  }
  ui.get = key => fields[key]
  const rule = ui.notificationValues(new Map([['reminder','30']]))
  assert.deepEqual(JSON.parse(JSON.stringify(rule)),{NoMail:true,Recipients:'',Channels:[2],Reminder:30,
    Stages:[{Minutes:15,Recipients:'ops@example.test',Channels:[3,4]}]})
})
