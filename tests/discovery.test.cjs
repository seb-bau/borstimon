const test = require('node:test')
const assert = require('node:assert/strict')
const {readFileSync} = require('node:fs')
const {join} = require('node:path')
const vm = require('node:vm')

const ui = vm.createContext({})
vm.runInContext(readFileSync(join(__dirname,'../prototype/discovery.js'),'utf8'),ui)

test('Ping enthält nur Typ und Intervall',() => {
  const device = {name:'Linux',interval:30,group:'Test',sshFingerprint:'privat',sensors:[],avg:4}
  assert.deepEqual(JSON.parse(JSON.stringify(ui.templateSpec(device,device))),{kind:'ping',interval:30})
})

test('SNMP verwendet Namen statt lokaler Indizes, SSH behält seine Ziele',() => {
  for (const kind of ['disk','ram','traffic']) {
    assert.equal(ui.templateSpec({},{kind,label:'LAN',target:'7',interval:60}).target,'LAN')
  }
  assert.equal(ui.templateSpec({},{kind:'cpu',target:'all',interval:60}).target,undefined)
  assert.equal(ui.templateSpec({},{kind:'ssh_service',target:'ssh.service',interval:60}).target,'ssh.service')
  assert.equal(ui.templateSpec({},{kind:'oid',target:'1.3.6',label:'Temperatur',interval:60}).label,'Temperatur')
})

test('HTTPS übernimmt virtuelle Hosts und ersetzt nur die Geräteadresse',() => {
  const item = {kind:'content',webConfig:{host:'web.test',port:443,path:'/info',expected:'ok'},interval:60}
  const spec = ui.templateSpec({address:'WEB.TEST'},item)
  assert.equal(spec.config.host,'')
  assert.equal(item.webConfig.host,'web.test')
  assert.equal(ui.templateSpec({address:'other.test'},item).config.host,'web.test')
  assert.match(ui.specTitle(spec),/Geräteadresse:443\/info/)
})
