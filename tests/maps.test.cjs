const test = require('node:test')
const assert = require('node:assert/strict')
const {readFileSync} = require('node:fs')
const {join} = require('node:path')
const vm = require('node:vm')

const ui = vm.createContext({URL,format:(value,unit) => value+' '+unit,state:s => s.state})
for (const file of ['snmp.js','dashboard.js','maps.js']) {
  vm.runInContext(readFileSync(join(__dirname,'../prototype',file),'utf8'),ui)
}

const items = [
  {id:1,name:'Kern',address:'192.0.2.1',sensors:[{kind:'traffic',id:10,label:'eth1'}]},
  {id:2,name:'Verteilung',address:'2001:0db8::1',sensors:[]},
  {id:3,name:'Verteilung',address:'drei.test',sensors:[]}
]

test('LLDP erkennt Chassis, Namen und IPv6, entfernt Gegenmeldungen und erhält parallele Ports',() => {
  const reports = new Map([
    [1,{name:'core.test',neighbors:[
      {local:'eth1',remote:'wan',addresses:['2001:db8::1'],name:'Verteilung'},
      {local:'eth2',remote:'wan2',chassis:'4:abcd'}
    ]}],
    [2,{chassis:'4:abcd',neighbors:[
      {local:'wan',remote:'eth1',name:'CORE.TEST.'}
    ]}]
  ])
  const {links,issues,known} = ui.matchNeighbors(items,reports,[])
  assert.equal(links.length,2)
  assert.equal(known,1)
  assert.equal(links[0].b,2)
  assert.equal(links[0].sensor,10)
  assert.equal(links[1].sensor,0)
  assert.equal(issues.length,0)
  assert.equal(ui.matchNeighbors(items,reports,links).links.length,0)
})

test('Unklare, widersprüchliche, unbekannte und eigene Ziele ergeben nur Hinweise',() => {
  const reports = new Map([[1,{neighbors:[
    {name:'Verteilung'},{name:'Kern'},{name:'Extern'},{name:'DREI.TEST',addresses:['2001:db8::1']}
  ]}]])
  const result = ui.matchNeighbors(items,reports,[])
  assert.equal(result.issues.length,4)
  assert.equal(result.links.length,0)
})

test('Automatische Anordnung berücksichtigt Kreise, getrennte Komponenten und einzelne Geräte',() => {
  const nodes = Array.from({length:1000},(_,i) => ({device:i+1}))
  const links = [{a:1,b:2},{a:1,b:3},{a:2,b:3},{a:4,b:5}]
  const positions = ui.arrangeNodes(nodes,links)
  assert.equal(new Set(positions.map(n => n.device)).size,1000)
  assert.equal(new Set(positions.map(n => n.x+','+n.y)).size,1000)
  assert.equal(ui.getRoute('#maps/12').page,'maps')
})

test('Auslastung nutzt die stärkere Richtung und blendet pausierte und veraltete Werte aus',() => {
  const sensor = {id:8,kind:'traffic',speed:1000,incoming:100,outgoing:550,status:1,state:'ok'}
  const devices = new Map([[1,{sensors:[]}],[2,{sensors:[sensor]}]])
  const link = {a:1,b:2,sensor:8}
  const traffic = () => ui.mapTraffic(link,devices)
  assert.equal(traffic().caption,'55 %')
  for (const state of ['stale','paused','pending']) {
    sensor.state = state
    assert.equal(traffic().live,false)
  }
  sensor.state = 'failed'
  sensor.status = 2
  assert.equal(traffic().caption,'Port inaktiv')
  link.sensor = 9
  assert.equal(traffic().status,'emptyDevice')
})
