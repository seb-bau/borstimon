const test = require('node:test')
const assert = require('node:assert/strict')
const { readFileSync } = require('node:fs')
const { join } = require('node:path')
const { runInNewContext } = require('node:vm')

const source = readFileSync(join(__dirname, '../prototype/model.js'), 'utf8')
const model = runInNewContext(source + '\n;({catalog, createSensor, readings, sensorState, exampleDevices})')

test('Alle Sensortypen liefern gültige Daten für jeden Zeitraum', () => {
  for (const [type, definition] of Object.entries(model.catalog)) {
    for (const target of definition.choices || [definition.example || '']) {
      const sensor = model.createSensor(type, target)
      const reference = model.readings(sensor)
      for (const hours of [1, 24, 168]) {
        const channels = model.readings(sensor, hours)
        assert.ok(channels.length)
        for (const [index, channel] of channels.entries()) {
          assert.equal(channel.values.length, 121)
          assert.equal(channel.current, reference[index].current)
          assert.ok(channel.values.every(value => Number.isFinite(value) && value >= 0))
          if (channel.unit === '%') assert.ok(channel.values.every(value => value <= 100))
        }
      }
    }
  }
})

test('Jeder Port erhält zwei eigene Kanäle und ein eigenes Intervall', () => {
  const sensors = model.catalog.traffic.choices.map(name => model.createSensor('traffic', name, 30))
  assert.equal(new Set(sensors.map(item => item.target)).size, sensors.length)
  for (const sensor of sensors) {
    const [incoming, outgoing] = model.readings(sensor)
    assert.equal(incoming.label, 'Eingehend')
    assert.equal(outgoing.label, 'Ausgehend')
    assert.equal(sensor.interval, 30)
    assert.notEqual(incoming.current, outgoing.current)
  }
  sensors[0].paused = true
  assert.equal(model.sensorState(sensors[1]), 'ok')
})

test('Nach dem Fortsetzen erscheint die Warnung wieder', () => {
  const disk = model.createSensor('disk', '/var')
  assert.equal(model.sensorState(disk), 'warn')
  disk.paused = true
  assert.equal(model.sensorState(disk), 'paused')
  disk.paused = false
  assert.equal(model.sensorState(disk), 'warn')
})

test('Die Beispieldaten lassen sich ohne Seiteneffekte neu erzeugen', () => {
  const devices = model.exampleDevices()
  const originalCount = devices[0].sensors.length
  devices[0].sensors.pop()
  assert.equal(model.exampleDevices()[0].sensors.length, originalCount)
})
