const test = require('node:test')
const assert = require('node:assert/strict')
const {readFileSync} = require('node:fs')
const {join} = require('node:path')
const vm = require('node:vm')

const ui = vm.createContext({format:(value,unit) => value+' '+unit})
for (const file of ['snmp.js','ssh.js','https.js','network.js','discovery.js','dashboard.js']) {
  vm.runInContext(readFileSync(join(__dirname,'../prototype',file),'utf8'),ui)
}

test('SNMP-Version und Felder bleiben auch beim Wechsel getrennt',() => {
  const values = new Map(Object.entries({version:'3',port:'161',community:'old',user:'name',auth:'SHA256',privacy:'none',authPassword:'example1'}))
  assert.equal(ui.snmpValues(values).community,undefined)
  assert.equal(ui.snmpValues(values).user,'name')
  values.set('version','2c')
  assert.deepEqual(JSON.parse(JSON.stringify(ui.snmpValues(values))),{version:'2c',port:161,community:'old'})
  assert.equal(ui.protocol({kind:'oid'},{snmpVersion:'3'}),'SNMPv3')
  assert.equal(ui.protocol({kind:'traffic'},{snmpVersion:'2c'}),'SNMPv2c')
})

test('DNS-Vorlage enthält das Messziel ohne letzte Messung',() => {
  const values = new Map(Object.entries({port:'53',name:' host.test ',expected:' 2001:db8::1 '}))
  const network = ui.networkValues('dns',values,'AAAA')
  const sensor = {network,kind:'dns',answer:'2001:db8::2',interval:30,incoming:4}
  const spec = ui.templateSpec({},sensor)
  assert.deepEqual(JSON.parse(JSON.stringify(spec)),{kind:'dns',interval:30,network:{port:53,record:'AAAA',name:'host.test',expected:'2001:db8::1'}})
  assert.match(ui.specTitle(spec),/host.test · AAAA · Port 53/)
  assert.equal(ui.reading(sensor),'4 ms')
  assert.equal(ui.protocol(sensor),'DNS')
})

test('TCP verwendet nur den gewählten Port',() => {
  const config = ui.networkValues('tcp',new Map([['port','22'],['name','host.test']]))
  assert.deepEqual(JSON.parse(JSON.stringify(config)),{port:22})
  assert.equal(ui.protocol({kind:'tcp',network:config}),'TCP')
  assert.equal(ui.networkStats('tcp',{problem:'Fehler'})[1][1],'Nicht erreichbar')
})
