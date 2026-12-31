const ports = ['Port 01 · Uplink', 'Port 02 · Server', 'Port 03 · WLAN', 'Port 04 · Büro']
const catalog = {
  ping: { group: 'Netzwerk', name: 'Ping', channels: [['Antwortzeit', 'ms', 2]] },
  traffic: {
    group: 'SNMPv2c', name: 'Datenverkehr', choices: ports,
    channels: [['Eingehend', 'Mbit/s', 320], ['Ausgehend', 'Mbit/s', 145]]
  },
  port: { group: 'SNMPv2c', name: 'Portstatus', choices: ports, binary: true },
  cpu: { group: 'SNMPv2c', name: 'CPU-Auslastung', channels: [['Auslastung', '%', 27]] },
  ram: { group: 'SNMPv2c', name: 'Arbeitsspeicher', channels: [['Belegt', '%', 56]] },
  storage: { group: 'SNMPv2c', name: 'Speicherplatz', choices: ['Volume 1', 'Volume 2'], channels: [['Belegt', '%', 68]] },
  uptime: { group: 'SNMPv2c', name: 'Betriebszeit', channels: [['Laufzeit', 'Tage', 142]] },
  oid: { group: 'SNMPv2c', name: 'Eigene OID', field: 'Numerische OID', example: '1.3.6.1.2.1.2.1.0', channels: [['Wert', '', 24]] },
  service: { group: 'SSH', name: 'Systemdienst', choices: ['nginx.service', 'ssh.service', 'mariadb.service', 'cron.service'], binary: true },
  disk: { group: 'SSH', name: 'Festplattenplatz', choices: ['/', '/var', '/home'], channels: [['Belegt', '%', 64]] },
  processor: { group: 'SSH', name: 'CPU-Auslastung', channels: [['Auslastung', '%', 35]] },
  memory: { group: 'SSH', name: 'Arbeitsspeicher', channels: [['Belegt', '%', 57]] },
  certificate: { group: 'HTTPS', name: 'Zertifikat', channels: [['Restlaufzeit', 'Tage', 65]] },
  content: { group: 'HTTPS', name: 'Inhaltsprüfung', field: 'Erwarteter Text', example: 'Willkommen', channels: [['Antwortzeit', 'ms', 122]] },
  script: { group: 'Erweiterungen', name: 'Eigenes Skript', field: 'Skriptname', example: 'backup.sh', channels: [['Wert', '', 7]] }
}

function createSensor(type, target = '', interval = 60) {
  return { type, target, interval, paused: false }
}

function exampleDevices() {
  return [
    { name: 'Core-Switch 01', address: '192.0.2.10', group: 'Netzwerk', sensors: [
      createSensor('traffic', ports[0], 30), createSensor('ping'), createSensor('cpu'),
      createSensor('ram'), createSensor('uptime'), createSensor('port', ports[1])
    ] },
    { name: 'Router 01', address: '192.0.2.1', group: 'Netzwerk', sensors: [
      createSensor('ping'), createSensor('traffic', ports[0]), createSensor('uptime')
    ] },
    { name: 'Webserver 01', address: '192.0.2.20', group: 'Server', sensors: [
      createSensor('disk', '/var'), createSensor('processor'), createSensor('memory'), createSensor('service', 'nginx.service')
    ] },
    { name: 'Datenbank 01', address: '192.0.2.21', group: 'Server', sensors: [
      createSensor('service', 'mariadb.service'), createSensor('disk', '/'), createSensor('ping')
    ] },
    { name: 'Webportal', address: 'portal.example.org', group: 'Webseiten', sensors: [
      createSensor('certificate'), createSensor('content', 'Willkommen')
    ] }
  ]
}

function sensorName(sensor) {
  return [catalog[sensor.type].name, sensor.target].filter(Boolean).join(' · ')
}

function readings(sensor, hours = 24) {
  const definition = catalog[sensor.type]
  const channels = definition.channels || [['Aktiv', '', 1]]
  const seed = Array.from(sensorName(sensor)).reduce((sum, char) => sum + char.codePointAt(0), 0)
  return channels.map(([label, unit, base], channel) => {
    const values = Array.from({ length: 121 }, (_, index) => {
      const elapsed = (index - 120) * hours / 120
      if (definition.binary) return 1
      if (sensor.type === 'uptime') return +(base + elapsed / 24).toFixed(2)
      if (sensor.type === 'certificate') return Math.floor(base - elapsed / 24)
      if (sensor.type === 'disk' && sensor.target === '/var') return +(87 + elapsed / 9).toFixed(1)
      const phase = seed + elapsed + channel
      const wave = 0.21 * Math.sin(phase) + 0.11 * Math.sin(phase * 2.7) + 0.09 * Math.cos(phase * 53)
      const value = base * (1 + wave)
      return +(unit === '%' ? Math.min(value, 100) : value).toFixed(2)
    })
    return { label, unit, values, current: values.at(-1) }
  })
}

function sensorState(sensor) {
  if (sensor.paused) return 'paused'
  if (sensor.type === 'disk' && readings(sensor)[0].current >= 80) return 'warn'
  return 'ok'
}
