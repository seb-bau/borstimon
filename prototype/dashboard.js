const glyphs = {
  topology:'M8 2h8v6H8zM2 16h7v6H2zM15 16h7v6h-7zM12 8v4M5.5 16v-4h13v4',
  report:'M4 3v18h17M9 16v-5m5 5V5m5 11V8',
  grid:'M3 3h7v7H3zM14 3h7v7h-7zM3 14h7v7H3zM14 14h7v7h-7z',
  server:'M4 3h16q1 0 1 1v6H3V4q0-1 1-1zM3 14h18v6q0 1-1 1H4q-1 0-1-1zM7 6.5h1M7 17.5h1',
  pulse:'M2 12h5l3-9 4 18 3-9h5',
  bell:'M4 17h16l-2-3V9a6 6 0 0 0-12 0v5zM10 20a2.5 2.5 0 0 0 4 0M12 2v1',
  star:'m12 2 3.1 6.4 7 1-5.1 5 1.2 7-6.2-3.3-6.2 3.3 1.2-7-5.1-5 7-1z',
  search:'M18 10.5a7.5 7.5 0 1 1-15 0 7.5 7.5 0 1 1 15 0M16 16l5 5',
  folder:'M3 6q0-2 2-2h5l2 3h7q2 0 2 2v9q0 2-2 2H5q-2 0-2-2z',
  home:'M3 10l9-8 9 8v10H15v-7H9v7H3z',
  next:'m9 6 6 6-6 6', fold:'m7 4 5 5 5-5M7 20l5-5 5 5', menu:'M3 6h18M3 12h18M3 18h18',
  plus:'M5 12h14M12 5v14', close:'M5 5l14 14M5 19 19 5',
  reload:'M20 5v6h-6M4 19v-6h6M20 11a8 8 0 0 0-15-3M4 13a8 8 0 0 0 15 3',
  moon:'M20.8 14A9 9 0 0 1 10 3.2 9 9 0 1 0 20.8 14z',
  sun:'M17 12a5 5 0 1 1-10 0 5 5 0 1 1 10 0M12 2v2M12 20v2M2 12h2M20 12h2M5 5l1 1M18 18l1 1M5 19l1-1M18 6l1-1',
  expand:'M3 9V3h6M15 3h6v6M21 15v6h-6M9 21H3v-6',
  shrink:'M9 3v6H3M21 9h-6V3M15 21v-6h6M3 15h6v6',
  more:'M5 12h.1M12 12h.1M19 12h.1',
  ok:'M22 12a10 10 0 1 1-20 0 10 10 0 1 1 20 0M7.5 12l3 3 6-6',
  failed:'M22 12a10 10 0 1 1-20 0 10 10 0 1 1 20 0M8.5 8.5l7 7M8.5 15.5l7-7',
  warn:'M10.3 4a2 2 0 0 1 3.4 0L22 18q1 2-2 2H4q-3 0-2-2zM12 9v4M12 16v.2',
  paused:'M22 12a10 10 0 1 1-20 0 10 10 0 1 1 20 0M9.5 9v6M14.5 9v6',
  settings:'M3 7h6M13 7h8M3 17h10M17 17h4M9 4h4v6H9zM13 14h4v6h-4z',
  users:'M14 8a4 4 0 1 1-8 0 4 4 0 1 1 8 0M2 20q0-5 8-5t8 5M17 4q6 4 0 8M20 15q2 1 2 5',
  lock:'M5 10h14v11H5zM8 10V7a4 4 0 0 1 8 0v3M12 14v3',
  logout:'M10 4H4v16h6M9 12h13m-5-5 5 5-5 5',
  clock:'M22 12a10 10 0 1 1-20 0 10 10 0 1 1 20 0M12 6v6l4 2',
  arrow:'M4 12h16M14 6l6 6-6 6'
}

function icon(name) {
  const svg = document.createElementNS('http://www.w3.org/2000/svg','svg')
  svg.setAttribute('viewBox','0 0 24 24')
  svg.setAttribute('class','glyph ' + name)
  svg.setAttribute('aria-hidden','true')
  const path = document.createElementNS(svg.namespaceURI,'path')
  path.setAttribute('d',glyphs[name])
  svg.append(path)
  return svg
}

function node(tag,cls,label = '') {
  const element = textElement(tag,label)
  element.className = cls
  return element
}

function keyButton(glyph,label,run) {
  const button = node('button','icon')
  button.type = 'button'
  button.title = label
  button.setAttribute('aria-label',label)
  button.append(icon(glyph))
  button.onclick = run
  return button
}

function linkTo(target,label,cls = '') {
  const a = node('a',cls,label)
  a.href = '#' + target
  return a
}

const pages = {dashboard:'Dashboard', devices:'Geräte', sensors:'Sensoren', maps:'Netzwerkkarten', alarms:'Aktive Alarme', favorites:'Favoriten', reports:'Berichte', system:'System'}
const labels = {ok:'In Ordnung',failed:'Fehler',warn:'Warnung',paused:'Pausiert',stale:'Veraltet',pending:'Ausstehend',blocked:'Abhängig',emptyDevice:'Ohne Sensor'}
let page = 'dashboard'
let pageNumber = 0
let sensorPage = 0
let overview = {favorites:[],active:[]}
let favorites = new Set()
let trendCache = new Map()
const pageSize = 24

function getRoute(hash) {
  const [target,part] = hash.slice(1).split('/')
  if (/^[1-9]\d*$/.test(target)) {
    return {page:'device',id:Number(target),sensor:part === 'ping' ? part : Number(part) || null}
  }
  return {page:Object.hasOwn(pages,target) ? target : 'dashboard',filter:Object.hasOwn(labels,part) ? part : ''}
}

function readRoute() {
  if (page === 'maps') {
    mapPointer = null
    if (!location.hash.startsWith('#maps')) mapObserver?.disconnect()
  }
  selectedRows.clear()
  const route = getRoute(location.hash)
  page = route.page === 'system' && !account.admin ? 'dashboard' : route.page
  selected = route.id
  activeSensor = route.sensor
  metric = 'avg'
  trafficView = 'rate'
  pageNumber = sensorPage = 0
  get('find').value = ''
  get('status').replaceChildren(new Option('Alle Status',''))
  for (const [status,name] of Object.entries(labels)) {
    if (status === 'emptyDevice' && page === 'sensors') continue
    get('status').append(new Option(name,status))
  }
  get('status').value = route.filter || ''
  document.body.classList.remove('menu')
  window.scrollTo(0,0)
}

function choose(id,source) {
  const target = '#' + id + (source ? '/' + (source < 0 ? 'ping' : source) : '')
  if (location.hash === target) {
    document.body.classList.remove('menu')
    window.scrollTo(0,0)
    return
  }
  location.hash = target
}

function groupTree(items) {
  const root = {children:new Map(),items:[],count:0,path:''}
  for (const device of items) {
    let parent = root
    for (const part of device.group.split('/')) {
      const path = parent === root ? part : parent.path + '/' + part
      if (!parent.children.has(part)) parent.children.set(part,{name:part.trim() || '/',path,children:new Map(),items:[],count:0})
      parent = parent.children.get(part)
      parent.count++
    }
    parent.items.push(device)
  }
  return root
}

function groupDialog(group) {
  const member = group.items[0]
  dialog('Gruppe · ' + group.path,'<div class="picker" id="groupActions"></div>',() => {})
  const actions = get('groupActions')
  actions.append(alertButton(member.groupPort ? 'SNMP-Zugang bearbeiten' : 'SNMP einrichten',() => groupCredentials(group.path)),
    sshGroupButton(group.path,member.sshGroupPort),
    alertButton('Alarmregeln',() => openAlerts('rules','g:' + group.path)),
    alertButton('Wartungsfenster',() => openAlerts('windows','g:' + group.path)))
  actions.children[1].textContent = member.sshGroupPort ? 'SSH-Zugang bearbeiten' : 'SSH einrichten'
}

function renderTree() {
  const tree = get('tree')
  const query = get('search').value.toLowerCase().trim()
  const fold = get('fold')
  fold.title = collapsed.size ? 'Alle Gruppen ausklappen' : 'Alle Gruppen einklappen'
  fold.setAttribute('aria-label',fold.title)
  const matches = devices.filter(d => matchesDevice(d,query))
  const root = groupTree(matches)
  const fragment = document.createDocumentFragment()
  function branch(group) {
    const open = !collapsed.has(group.path)
    const container = node('div','branch')
    const bar = node('div','groupBar')
    const heading = node('button','group')
    heading.title = group.path
    heading.setAttribute('aria-expanded',Boolean(open))
    heading.append(icon('next'),icon('folder'),node('span','truncate',group.name),textElement('small',group.count))
    heading.onclick = () => {
      if (open) collapsed.add(group.path)
      else collapsed.delete(group.path)
      renderTree()
    }
    bar.append(heading)
    if (account.admin && group.items.length) bar.append(keyButton('more','Gruppe verwalten · ' + group.path,() => groupDialog(group)))
    container.append(bar)
    if (!open) return container
    const children = node('div','children')
    for (const child of group.children.values()) children.append(branch(child))
    for (const device of group.items) {
      const status = device.blocker ? 'blocked' : deviceState(device)
      const row = linkTo(device.id,'','treeDevice')
      row.title = device.name + ' · ' + device.address + ' · ' + labels[status]
      row.setAttribute('aria-current',device.id === selected)
      row.append(node('i','dot ' + status),node('span','truncate',device.name))
      if (favorites.has('d' + device.id)) row.append(icon('star'))
      children.append(row)
    }
    container.append(children)
    return container
  }
  for (const group of root.children.values()) fragment.append(branch(group))
  if (!matches.length) fragment.append(node('small','hint',devices.length ? 'Keine Treffer' : 'Noch keine Geräte'))
  tree.replaceChildren(fragment)
}

function matchesDevice(device,query) {
  return [device.name,device.address,device.group].some(value => value.toLowerCase().includes(query))
}

function star(device,item) {
  const source = item ? sourceId(item) : null
  const key = item ? 's' + source : 'd' + device.id
  const active = favorites.has(key)
  const label = (item ? device.name + ' · ' + sensorTitle(item) : device.name) + (active ? ' aus Favoriten entfernen' : ' zu Favoriten hinzufügen')
  const button = keyButton('star',label,async () => {
    button.disabled = true
    try {
      await request('/favorites',active ? 'DELETE' : 'PUT',item ? {source} : {device:device.id},'/api')
      await refresh()
    } catch (error) {
      message(error)
    } finally {
      button.disabled = false
    }
  })
  button.classList.add('favorite')
  button.setAttribute('aria-pressed',active)
  return button
}

function rowsOf(items) {
  return items.flatMap(device => sensorList(device).map(item => ({device,item,
    status:device.blocker && !item.paused && !item.scheduledOff ? 'blocked' : state(item)})))
}

function countsOf(rows) {
  const counts = {}
  for (const row of rows) counts[row.status] = (counts[row.status] || 0) + 1
  return counts
}

function reading(item) {
  if (!item.kind) return format(item.avg,'ms')
  if (item.kind === 'traffic') return '↓ ' + bandwidth(item.incoming) + '  ↑ ' + bandwidth(item.outgoing)
  if (item.kind === 'uptime') return duration(item.incoming)
  if (item.kind === 'ssh_service') return serviceStates[item.status] || '—'
  if (item.network) return format(item.incoming,'ms')
  return format(item.incoming,webUnits[item.kind] || (resourceNames[item.kind] || linuxNames[item.kind] ? '%' : ''))
}

function protocol(item,device) {
  if (item.network) return item.kind === 'dns' ? 'DNS' : 'TCP'
  return !item.kind ? 'ICMP' : webNames[item.kind] ? 'HTTPS' : linuxNames[item.kind] ? 'SSH' : device?.snmpVersion === '3' ? 'SNMPv3' : 'SNMPv2c'
}

function titled(title,sub) {
  const cell = node('span','caption')
  cell.append(textElement('strong',title),textElement('small',sub))
  return cell
}

function badge(status) {
  return node('span','badge ' + status,labels[status])
}

function sensorLink(device,item) {
  return linkTo(device.id + '/' + (item.kind ? item.id : 'ping'),'','rowLink')
}

function sectionHead(title,target,more) {
  const head = node('div','sectionHead')
  head.append(textElement('h2',title))
  if (target) {
    const link = linkTo(target,more,'moreLink')
    link.append(icon('arrow'))
    head.append(link)
  }
  return head
}

function empty(symbol,title,description) {
  const box = node('div','empty')
  box.append(icon(symbol),textElement('h2',title),textElement('p',description))
  return box
}

function pagination(root,count,current,go) {
  if (count <= pageSize) return
  const controls = node('div','pager')
  const back = alertButton('Zurück',() => go(current-1))
  const next = alertButton('Weiter',() => go(current+1))
  back.disabled = current === 0
  next.disabled = (current+1)*pageSize >= count
  controls.append(back,textElement('span', (current*pageSize+1) + '–' + Math.min((current+1)*pageSize,count) + ' von ' + count), next)
  root.append(controls)
}

function miniChart(item) {
  const box = node('span','spark')
  box.dataset.source = sourceId(item)
  box.dataset.interval = item.interval
  box.dataset.stamp = item.at || ''
  box.setAttribute('role','img')
  box.setAttribute('aria-label','Verlauf der letzten Stunde')
  return box
}

function sparkPaths(samples,now,interval) {
  const values = samples.flatMap(point => point.slice(1)).filter(Number.isFinite)
  if (!values.length) return ''
  const low = Math.min(...values)
  const high = Math.max(...values)
  const output = []
  for (const index of [1,2]) {
    let path = []
    function finish() {
      if (!path.length) return
      const color = index === 1 ? 'currentColor' : 'var(--secondary)'
      const [x,y] = path[0]
      if (path.length === 1) output.push(`<circle cx="${x}" cy="${y}" r="2" fill="${color}"/>`)
      else {
        const d = 'M' + path.join('L')
        if (index === 1) output.push(`<path fill="currentColor" opacity=".12" d="${d}V50H${x}Z"/>`)
        output.push(`<path fill="none" stroke="${color}" stroke-width="1.8" vector-effect="non-scaling-stroke" d="${d}"/>`)
      }
      path = []
    }
    let previous
    for (const point of samples) {
      if (point[0] - previous > interval*2200 || point[index] == null) finish()
      if (point[index] != null) {
        const x = Math.round(300*(1-(now-point[0])/3600000))
        const y = high === low ? 25 : Math.round(44-38*(point[index]-low)/(high-low))
        path.push([x,y])
      }
      previous = point[0]
    }
    finish()
  }
  return output.join('')
}

async function paintTrends() {
  const boxes = Array.from(document.querySelectorAll('.spark'))
  if (!boxes.length) return
  const needed = new Set()
  const keep = new Map()
  for (const box of boxes) {
    const {source,stamp} = box.dataset
    const saved = trendCache.get(source)
    if (saved && saved.stamp === stamp && Date.now()-saved.time < 60000) {
      box.innerHTML = saved.chart
      keep.set(source,saved)
    } else needed.add(source)
  }
  trendCache = keep
  if (!needed.size) return
  try {
    const data = await request('/trends?sources=' + [...needed].join(','),'GET',undefined,'/api')
    for (const box of boxes) {
      const {source,stamp,interval} = box.dataset
      if (!box.isConnected || !needed.has(source)) continue
      const paths = sparkPaths(data.series[source] || [],Date.parse(data.now),Number(interval))
      const chart = paths ? `<svg viewBox="0 0 300 50" preserveAspectRatio="none">${paths}</svg>` : '<small>Keine Messwerte</small>'
      box.innerHTML = chart
      trendCache.set(source,{chart,stamp,time:Date.now()})
    }
  } catch {
    for (const box of boxes) if (needed.has(box.dataset.source)) box.textContent = 'Verlauf nicht verfügbar'
  }
}

function sensorRow({device,item,status},detail = false) {
  const row = node('div','tableRow')
  const link = sensorLink(device,item)
  if (detail && selectedSensor(device) === item) row.classList.add('current')
  link.append(titled(sensorTitle(item),detail ? protocol(item,device) + ' · alle ' + item.interval + ' s' : device.name + ' · ' + protocol(item,device)),
    badge(status),node('span','value',reading(item)),miniChart(item))
  row.append(link,star(device,item))
  return row
}

function deviceRow({device,status}) {
  const row = node('div','tableRow')
  const link = linkTo(device.id,'','rowLink deviceRow')
  const size = sensorList(device).length
  link.append(titled(device.name,device.address),badge(status),node('span','value',device.group),textElement('small',size + (size === 1 ? ' Sensor' : ' Sensoren')))
  row.append(link,star(device))
  return row
}

function drawSensorList(device) {
  const list = get('list')
  const rows = rowsOf([device])
  list.hidden = !rows.length
  list.replaceChildren(sectionHead('Sensoren (' + rows.length + ')'))
  sensorPage = Math.min(sensorPage,Math.max(0,Math.ceil(rows.length/pageSize)-1))
  for (const row of rows.slice(sensorPage*pageSize,(sensorPage+1)*pageSize)) list.append(sensorRow(row,true))
  pagination(list,rows.length,sensorPage,index => {
    sensorPage = index
    drawSensorList(device)
    paintTrends()
    list.scrollIntoView()
  })
}

function alarmRow({alarm,device,item}) {
  const row = sensorLink(device,item)
  row.className = 'alarmLine'
  const severity = alarm.level === 2 ? 'failed' : 'warn'
  const status = badge(severity)
  status.textContent = alertLevels[alarm.level]
  const since = new Date(alarm.since)
  const today = since.toDateString() === new Date().toDateString()
  const time = node('time','since',today ? since.toLocaleTimeString('de-DE',{hour:'2-digit',minute:'2-digit'}) :
    since.toLocaleDateString('de-DE',{day:'2-digit',month:'2-digit'}))
  time.title = 'Seit ' + since.toLocaleString('de-DE')
  time.dateTime = alarm.since
  const name = device.name + ' · ' + sensorTitle(item)
  row.title = name + ' · ' + alarm.reason + ' · ' + time.title
  const detail = (alarm.acknowledged ? 'Quittiert · ' : '') + (alarm.reason || alarmMetrics[alarm.metric])
  row.append(status,titled(name + (device.maintenance ? ' · Wartung' : ''),detail),time,icon('next'))
  if (!account.admin) return row
  const wrapper = node('div','incidentRow')
  wrapper.append(row,alertButton(alarm.acknowledged ? 'Verlauf' : 'Bearbeiten',() => openIncident(alarm.incident)))
  return wrapper
}

function totals(rows) {
  const counts = countsOf(rows)
  const cards = node('div','totals')
  for (const [status,title] of [['','Sensoren'],['ok','In Ordnung'],['failed','Fehler'],['warn','Warnungen'],['paused','Pausiert']]) {
    const link = linkTo(status ? 'sensors/' + status : 'sensors','','total ' + (status || 'all'))
    const symbol = node('span','symbol')
    symbol.append(icon(status || 'pulse'))
    link.append(symbol,textElement('span',title),textElement('strong',(status ? counts[status] || 0 : rows.length).toLocaleString('de-DE')))
    cards.append(link)
  }
  return cards
}

function deviceHealth(rows) {
  const panel = node('section','health')
  const counts = countsOf(rows)
  const content = node('div','healthBody')
  const legend = node('div','healthLegend')
  const ring = node('div','ring')
  const arcs = []
  let offset = 0
  for (const [status,title] of Object.entries(labels)) {
    const count = counts[status] || 0
    if (!count && !['ok','failed','warn','paused'].includes(status)) continue
    const length = count / rows.length * 100
    if (count) {
      arcs.push(`<circle class="${status}" pathLength="100" cx="60" cy="60" r="52" stroke-dasharray="${length} 100" stroke-dashoffset="-${offset}"/>`)
      offset += length
    }
    const link = linkTo('devices/' + status,'','legendRow')
    link.append(node('i','dot ' + status),textElement('span',title),textElement('strong',count))
    legend.append(link)
  }
  ring.innerHTML = `<svg viewBox="0 0 120 120" aria-hidden="true">${arcs.join('')}</svg>`
  ring.append(textElement('strong',rows.length),textElement('small',rows.length === 1 ? 'Gerät' : 'Geräte'))
  content.append(ring,legend)
  panel.append(sectionHead('Gerätestatus','devices','Alle'),content)
  return panel
}

function trendCard({device,item,status},index) {
  const panel = node('section','trendCard tone' + index)
  const link = sensorLink(device,item)
  link.append(titled(sensorTitle(item),device.name),node('strong','trendValue',reading(item)),miniChart(item))
  panel.append(link,star(device,item),node('i','dot ' + status))
  return panel
}

function drawDashboard(board,rows,deviceRows,alarms) {
  if (!devices.length) {
    const start = node('section','welcome')
    start.append(empty('server','Noch keine Geräte',account.admin ? 'Lege dein erstes Gerät an und wähle anschließend einen Sensor aus.' : 'Hier erscheinen die Geräte, sobald sie angelegt sind.'))
    board.append(start)
    return
  }
  board.append(totals(rows))
  const other = rows.filter(row => !['failed','warn','paused','ok'].includes(row.status))
  if (other.length) {
    const sub = node('div','extraCounts')
    for (const [status,count] of Object.entries(countsOf(other))) sub.append(linkTo('sensors/' + status,count + ' · ' + labels[status]))
    board.append(sub)
  }
  const split = node('div','split')
  const panel = node('section','alerts')
  const head = sectionHead('Aktive Alarme','alarms','Alle anzeigen')
  head.firstChild.append(node('span','counter',alarms.length))
  panel.append(head)
  for (const row of alarms.slice(0,4)) panel.append(alarmRow(row))
  if (!alarms.length) {
    const failed = rows.filter(row => row.status === 'failed').length
    const box = empty(failed ? 'warn' : 'ok','Keine aktiven Alarme',failed ? 'Sensorfehler ohne aktiven Alarm' : 'Zurzeit liegt keine aktive Alarmmeldung vor.')
    if (failed) box.append(linkTo('sensors/failed','Fehler anzeigen','moreLink'))
    panel.append(box)
  }
  split.append(panel,deviceHealth(deviceRows))
  board.append(split)
  const preferred = rows.filter(row => favorites.has('s' + sourceId(row.item)))
  const remaining = rows.filter(row => !favorites.has('s' + sourceId(row.item)) && !row.item.paused && !row.item.scheduledOff && row.item.at &&
    (row.item.kind ? row.item.incoming : row.item.avg) != null)
  const chosen = preferred.slice(0,3)
  for (const row of remaining) {
    if (chosen.length >= 3) break
    if (!chosen.some(pick => pick.device === row.device)) chosen.push(row)
  }
  for (const row of remaining) {
    if (chosen.length >= 3) break
    if (!chosen.includes(row)) chosen.push(row)
  }
  if (chosen.length) {
    const heading = sectionHead('Live-Verläufe','sensors','Alle Sensoren')
    heading.classList.add('liveHead')
    heading.firstChild.append(textElement('small','Letzte Stunde'))
    const grid = node('div','trendGrid')
    chosen.forEach((row,index) => grid.append(trendCard(row,index)))
    board.append(heading,grid)
  }
}

function drawOverview() {
  const board = get('board')
  if (page === 'maps') return drawMaps(board)
  if (page === 'reports') return drawReports(board)
  board.replaceChildren()
  const rows = rowsOf(devices)
  const bySource = new Map(rows.map(row => [sourceId(row.item),row]))
  const alarms = overview.active.flatMap(alarm => {
    const row = bySource.get(alarm.source)
    return row && !row.device.blocker && !row.item.paused && !row.item.scheduledOff ? [{...row,alarm}] : []
  })
  const deviceRows = devices.map(device => ({device,status:device.blocker ? 'blocked' : deviceState(device)}))
  get('importCSV').hidden = !account.admin || page !== 'devices'
  get('filters').hidden = page === 'dashboard' || page === 'system'
  get('openAlerts').hidden = !account.admin || page !== 'alarms'
  get('inventoryTools').hidden = !account.admin || !['devices','dashboard'].includes(page)
  get('pageName').textContent = get('path').textContent = pages[page]
  if (page === 'system') return drawSystem(board)
  const groups = new Set(devices.map(d => d.group)).size
  get('subtitle').textContent = devices.length + (devices.length === 1 ? ' Gerät' : ' Geräte') + ' in ' + groups + (groups === 1 ? ' Gruppe' : ' Gruppen')
  if (page === 'dashboard') return drawDashboard(board,rows,deviceRows,alarms)
  const query = get('find').value.trim().toLowerCase()
  const filter = get('status').value
  get('status').hidden = page === 'alarms'
  const entries = page === 'alarms' ? alarms : page === 'devices' ? deviceRows : page === 'sensors' ? rows :
    [...deviceRows.filter(row => favorites.has('d' + row.device.id)),...rows.filter(row => favorites.has('s' + sourceId(row.item)))]
  const filtered = entries.filter(row => (!filter || row.status === filter) &&
    (matchesDevice(row.device,query) || row.item && sensorTitle(row.item).toLowerCase().includes(query) || row.alarm?.reason.toLowerCase().includes(query)))
  get('subtitle').textContent = filtered.length + ' von ' + entries.length + (entries.length === 1 ? ' Eintrag' : ' Einträgen')
  const panel = node('section','directory')
  const selectRow = account.admin && ['devices','sensors'].includes(page) && entries.length ? directorySelection(panel,entries,filtered) : null
  if (!filtered.length) {
    if (query || filter) panel.append(empty('search','Keine Treffer','Ändere die Suche oder den Statusfilter.'))
    else if (page === 'favorites') panel.append(empty('star','Noch keine Favoriten','Markiere Geräte oder Sensoren mit dem Stern.'))
    else if (page === 'alarms') panel.append(empty('ok','Keine aktiven Alarme','Hier erscheinen aktuelle Warnungen und kritische Alarme.'))
    else panel.append(empty('server','Noch keine Einträge','Hier erscheinen die überwachten ' + pages[page] + '.'))
  }
  pageNumber = Math.min(pageNumber,Math.max(0,Math.ceil(filtered.length/pageSize)-1))
  for (const row of filtered.slice(pageNumber*pageSize,(pageNumber+1)*pageSize)) {
    const element = row.alarm ? alarmRow(row) : row.item ? sensorRow(row) : deviceRow(row)
    if (selectRow) selectRow(element,row)
    panel.append(element)
  }
  pagination(panel,filtered.length,pageNumber,index => {
    pageNumber = index
    drawOverview()
    paintTrends()
    window.scrollTo(0,0)
  })
  board.append(panel)
}

function deviceActions(device) {
  dialog(device.name,'<div class="picker" id="deviceActions"></div>',() => {})
  const box = get('deviceActions')
  box.append(alertButton('Gerät bearbeiten',() => deviceDialog(device)),
    alertButton('Vorlage anwenden',() => openTemplates(device)),
    alertButton('Als Vorlage speichern',() => editTemplate(null,device)),
    alertButton('Klonen',() => deviceDialog(device,true)),
    alertButton('Alarmregeln',() => openAlerts('rules','d:' + device.id)),
    alertButton('Wartungsfenster',() => openAlerts('windows','d:' + device.id)),
    alertButton(device.ownAccess ? 'SNMP · Eigener Zugang' : device.port ? 'SNMP · Geerbt' : 'SNMP einrichten',() => credentials(device)),
    alertButton('SNMP-Browser',() => withAccess(device,browserDialog)),sshButton(device))
}

function setTheme(dark) {
  document.body.classList.toggle('dark',dark)
  const button = get('theme')
  button.title = dark ? 'Hellmodus' : 'Dunkelmodus'
  button.setAttribute('aria-label',button.title)
  button.replaceChildren(icon(dark ? 'sun' : 'moon'))
}

function wallMode(on) {
  document.body.classList.toggle('wall',on)
  get('screen').title = on ? 'Vollbild beenden' : 'Vollbild'
  get('screen').setAttribute('aria-label',get('screen').title)
  get('screen').replaceChildren(icon(on ? 'shrink' : 'expand'))
}

function profileMenu(open) {
  get('accountMenu').hidden = !open
  get('profile').setAttribute('aria-expanded',open)
}

function startDashboard() {
  get('systemLink').hidden = !account.admin
  get('identity').replaceChildren(textElement('strong',account.username),textElement('small',account.admin ? 'Administrator' : 'Leserechte'))
  get('avatar').textContent = account.username.slice(0,2).toUpperCase()
  get('openTemplates').onclick = () => openTemplates()
  get('openDiscovery').onclick = openDiscovery
  get('profile').onclick = () => profileMenu(get('accountMenu').hidden)
  document.addEventListener('click',event => {
    if (!get('profile').contains(event.target)) profileMenu(false)
    if (event.target.closest('aside a')) document.body.classList.remove('menu')
  })
  const key = 'borstimon.theme.' + account.username
  let dark = window.matchMedia?.('(prefers-color-scheme: dark)').matches || false
  try {
    const saved = localStorage.getItem(key)
    if (saved) dark = saved === 'dark'
  } catch {}
  setTheme(dark)
  get('theme').onclick = () => {
    dark = !dark
    setTheme(dark)
    try { localStorage.setItem(key,dark ? 'dark' : 'light') } catch {}
  }
  get('screen').onclick = async () => {
    if (document.fullscreenElement) return document.exitFullscreen()
    if (document.body.classList.contains('wall')) return wallMode(false)
    wallMode(true)
    try { await document.documentElement.requestFullscreen() } catch {}
  }
  document.onfullscreenchange = () => wallMode(Boolean(document.fullscreenElement))
  document.addEventListener('keydown',event => {
    if (event.key === 'Escape' && !modal.open) {
      profileMenu(false)
      document.body.classList.remove('menu')
      if (!document.fullscreenElement) wallMode(false)
    }
  })
  get('reload').onclick = () => {
    cachedHistory = null
    refresh()
  }
  get('shade').onclick = () => document.body.classList.remove('menu')
  get('fold').onclick = () => {
    const fold = !collapsed.size
    collapsed.clear()
    get('search').value = ''
    if (fold) for (const device of devices) {
      const parts = device.group.split('/')
      for (let i=1;i<=parts.length;i++) collapsed.add(parts.slice(0,i).join('/'))
    }
    renderTree()
  }
  get('find').oninput = get('status').onchange = () => {
    pageNumber = 0
    history.replaceState(null,'','#' + page + (get('status').value ? '/' + get('status').value : ''))
    drawOverview()
    paintTrends()
  }
  readRoute()
}

function updateLayout(device,data) {
  if (!device) activeChart = null
  const title = device ? device.name : pages[page]
  document.title = title + ' · BorstiMon'
  get('alarmCount').textContent = overview.active.length
  get('alarmCount').hidden = !overview.active.length
  for (const link of get('pages').children) link.setAttribute('aria-current',link.hash === '#' + (device ? 'devices' : page))
  renderTree()
  get('overview').hidden = Boolean(device)
  get('device').hidden = !device
  if (device) {
    get('board').replaceChildren()
    render(device,data)
  } else {
    get('detail').hidden = get('list').hidden = true
    get('device').replaceChildren()
    get('list').replaceChildren()
    get('detail').replaceChildren()
    drawOverview()
  }
  paintTrends()
}
