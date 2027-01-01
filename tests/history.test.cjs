const test = require('node:test')
const assert = require('node:assert/strict')
const {readFileSync} = require('node:fs')
const {join} = require('node:path')
const vm = require('node:vm')

const ui = vm.createContext({hours:43800,metric:'avg'})
vm.runInContext(readFileSync(join(__dirname,'../prototype/history.js'),'utf8'),ui)

test('Zeiträume und Kalenderjahre sind auswählbar',() => {
  const ranges = ui.rangeButtons()
  for (const hours of [1,24,168,720,8760,43800]) assert.ok(ranges.includes('data-hours="' + hours + '"'))
  assert.match(ranges,/aria-pressed="true">5 Jahre/)
  assert.match(ui.axisDate(Date.UTC(2024,1,29),43800),/2024/)
})

test('Unterschiedliche Stichprobengrößen und Einheiten verändern die Gewichtung nicht',() => {
  const data = [
    {incoming:2000,min:{incoming:1000},max:{incoming:7000},count:{incoming:10}},
    {incoming:null},
    {incoming:13000,count:{incoming:1}}
  ]
  const series = ui.chartSeries(data,'incoming',1000)
  assert.equal(series.summary.mean,3)
  assert.equal(series.summary.min,1)
  assert.equal(series.summary.max,13)
  assert.equal(series.samples[0].max,7)
  assert.equal(series.samples[1],null)
  assert.equal(ui.chartSeries(data,'incoming',0).summary,null)
})

test('Traffic, Einheit und gewählter Kanal passen zur Kurve',() => {
  for (const [view,key] of [['rate','incoming'],['usage','incoming'],['discards','inDiscards'],['errors','inErrors']]) {
    const channels = ui.chartChannels('traffic',view)
    assert.equal(channels[0],key)
    assert.equal(channels.length,2)
  }
  assert.equal(ui.chartChannels(null,'','loss')[0],'loss')
  assert.equal(ui.chartSeries([{incoming:45}],'incoming',.5).summary.mean,90)
})

test('Die Kurve unterbricht bei fehlenden Werten und großen Zeitabständen',() => {
  const series = ui.chartSeries([{avg:0},{avg:null},{avg:2},{avg:4},{avg:5}],'avg',1)
  const times = [0,5,10,15,40]
  const paths = ui.seriesPaths(series,times,x=>x,y=>y,7,0)
  assert.match(paths,/M0,0l0 .02M10,2l0 .02L15,4M40,5/)
  assert.equal(ui.nearestTime(times,7),1)
  assert.equal(ui.nearestTime(times,8),2)
  assert.equal(ui.nearestTime(times,80),4)
})

test('Ein unveränderter Sensor verwendet die letzte Zeitreihe erneut',async () => {
  let calls = 0
  ui.request = async path => ({path,call:++calls})
  ui.sourceId = item => item.id
  const sensor = {id:12,kind:'cpu',at:'one'}
  const device = {id:1}
  await ui.loadHistory(device,sensor)
  await ui.loadHistory(device,sensor)
  assert.equal(calls,1)
  await ui.loadHistory(device,{...sensor,at:'two'})
  assert.equal(calls,2)
  ui.hours = 720
  const changed = await ui.loadHistory(device,sensor)
  assert.equal(changed.path,'/1/history?hours=720&sensor=12')
  assert.equal(calls,3)
})
