let networkMaps = []
let mapPointer = null
let mapSaving = false

function arrangeNodes(nodes,links) {
  const adjacency = new Map(nodes.map(n => [n.device,new Set()]))
  for (const {a,b} of links) {
    adjacency.get(a)?.add(b)
    adjacency.get(b)?.add(a)
  }
  const roots = [...adjacency.keys()].sort((a,b) => adjacency.get(b).size-adjacency.get(a).size)
  const seen = new Set()
  const rows = []
  const columns = Math.max(4,Math.ceil(Math.sqrt(nodes.length)))
  const isolated = []
  function addLevel(ids) {
    for (let i=0;i<ids.length;i+=columns) rows.push(ids.slice(i,i+columns))
  }
  for (const id of roots) {
    if (!adjacency.get(id).size) {
      isolated.push(id)
      continue
    }
    if (seen.has(id)) continue
    let level = [id]
    seen.add(id)
    while (level.length) {
      addLevel(level)
      const next = []
      for (const parent of level) {
        for (const child of adjacency.get(parent)) {
          if (!seen.has(child) && adjacency.has(child)) {
            seen.add(child)
            next.push(child)
          }
        }
      }
      level = next
    }
  }
  addLevel(isolated)
  return rows.flatMap((row,i) => row.map((device,j) => ({device,x:320*(j-(row.length-1)/2),y:i*220})))
}

function mapAddress(address) {
  const value = address.trim().toLowerCase().replace(/\.$/,'')
  if (value.includes(':')) {
    try { return new URL('http://['+value+']/').hostname } catch {}
  }
  return value
}

function mapLinkKey(link) {
  const {a,b,port_a,port_b} = link
  return JSON.stringify(a < b ? [a,b,port_a,port_b] : [b,a,port_b,port_a])
}

function portSensor(device,port) {
  const matches = device.sensors.filter(s => s.kind === 'traffic' && s.label === port && port)
  return matches.length === 1 ? matches[0].id : 0
}

function matchNeighbors(items,reports,existing) {
  const index = new Map()
  const byId = new Map(items.map(item => [item.id,item]))
  function add(key,id) {
    if (!key) return
    if (!index.has(key)) index.set(key,new Set())
    index.get(key).add(id)
  }
  for (const device of items) {
    const report = reports.get(device.id)
    add(mapAddress(device.address),device.id)
    add(mapAddress(device.name),device.id)
    if (report?.name) add(mapAddress(report.name),device.id)
    if (report?.chassis) add('chassis/' + report.chassis,device.id)
  }
  const seen = new Set(existing.map(mapLinkKey))
  const links = [], issues = []
  let known = 0
  for (const device of items) {
    for (const peer of reports.get(device.id)?.neighbors || []) {
      const keys = (peer.addresses || []).map(mapAddress)
      if (peer.chassis) keys.push('chassis/' + peer.chassis)
      if (peer.name) keys.push(mapAddress(peer.name))
      let candidates
      for (const key of keys) {
        const ids = index.get(key)
        if (!ids) continue
        candidates = candidates ? new Set([...candidates].filter(id => ids.has(id))) : ids
      }
      const target = candidates?.size === 1 && byId.get([...candidates][0])
      if (!target || target === device) {
        const name = peer.name || peer.addresses?.[0] || peer.chassis || 'Unbekannt'
        issues.push(device.name+' · '+peer.local+' → '+name+' · '+(candidates ? 'Zuordnung nicht eindeutig' : 'Kein Treffer auf der Karte'))
        continue
      }
      const link = {a:device.id,b:target.id,port_a:peer.local,port_b:peer.remote,lldp:true,
        sensor:portSensor(device,peer.local) || portSensor(target,peer.remote)}
      const key = mapLinkKey(link)
      if (seen.has(key)) {
        known++
        continue
      }
      seen.add(key)
      links.push(link)
    }
  }
  return {links,issues,known}
}

function mapDevices(map) {
  const ids = new Set(map.nodes.map(n => n.device))
  return devices.filter(d => ids.has(d.id))
}

function mapTraffic(link,byId) {
  for (const id of [link.a,link.b]) {
    const device = byId.get(id)
    const sensor = device?.sensors.find(s => s.kind === 'traffic' && s.id === link.sensor)
    if (!sensor) continue
    const status = state(sensor)
    const live = ['ok','warn','failed'].includes(status) && !sensor.problem && sensor.status !== 2 && sensor.incoming != null
    const usage = live && sensor.speed && sensor.incoming != null && sensor.outgoing != null
      ? Math.max(sensor.incoming,sensor.outgoing)*100/sensor.speed : null
    const caption = sensor.status === 2 && status === 'failed' ? 'Port inaktiv' : !live ? labels[status]
      : usage == null ? bandwidth(sensor.incoming) : format(usage,'%')
    return {sensor,device,status,caption,live}
  }
  return {status:'emptyDevice',caption:link.lldp ? 'LLDP' : 'Manuell'}
}

async function changeMap(map,changes,fit = false) {
  if (mapSaving) return
  const form = modal.open ? modal.querySelector('form') : null
  const errorBox = form ? get('formError') : get('error')
  const remove = changes === null
  const data = remove ? {revision:map.revision} : {
    name:map?.name,revision:map?.revision,nodes:map?.nodes,links:map?.links,...changes
  }
  mapSaving = true
  const fields = form?.querySelectorAll(':enabled')
  fields?.forEach(field => field.disabled = true)
  try {
    const result = await templateAPI('/maps'+(map ? '/'+map.id : ''),remove ? 'DELETE' : map ? 'PUT' : 'POST',data)
    if (form?.isConnected) modal.close()
    if (page === 'maps') {
      if (fit) get('mapStage')?.remove()
      if (!map || remove) history.replaceState(null,'',remove ? '#maps' : '#maps/'+result.id)
      message(null)
    }
  } catch (error) {
    fields?.forEach(field => field.disabled = false)
    message(error,errorBox.isConnected ? errorBox : get('error'))
  } finally {
    mapSaving = false
    lastView = null
    await refresh()
  }
}

function editMap(map) {
  dialog(map ? 'Karte bearbeiten' : 'Neue Netzwerkkarte',`<label>Kartenname<input name="name" required maxlength="64" placeholder="z. B. Standort Nord"></label>
    <input id="batchSearch" type="search" placeholder="Geräte nach Name, Gruppe oder Adresse filtern" aria-label="Geräte filtern">
    ${batchPicker}
    <div class="actions"><button type="button" id="deleteMap">Karte löschen</button>
    <button class="primary" id="batchStart">Speichern</button></div>`,fields => {
    const items = chosen()
    if (!items.length) return
    const ids = new Set(items.map(item => item.id))
    const links = (map?.links || []).filter(l => ids.has(l.a) && ids.has(l.b))
    if (map && links.length !== map.links.length && !confirm('Die Verbindungen abgewählter Geräte von dieser Karte entfernen? Geräte und Alarmabhängigkeiten bleiben bestehen.')) return
    const nodes = (map?.nodes || []).filter(n => ids.has(n.device))
    const present = new Set(nodes.map(n => n.device))
    const top = nodes.length ? Math.max(...nodes.map(n => n.y))+220 : 0
    const added = arrangeNodes(items.filter(d => !present.has(d.id)).map(d => ({device:d.id})),[])
    changeMap(map,{name:fields.get('name'),links,nodes:nodes.concat(added.map(n => ({...n,y:n.y+top})))},true)
  })
  modal.classList.add('wide')
  modal.querySelector('[name=name]').value = map?.name || ''
  const chosen = selectionList(devices,false)
  const remove = get('deleteMap')
  remove.hidden = !map
  remove.onclick = () => {
    if (confirm('Karte löschen? Geräte, Sensoren und Alarmabhängigkeiten bleiben bestehen.')) changeMap(map,null)
  }
  if (map) {
    const ids = new Set(map.nodes.map(n => n.device))
    const boxes = get('batchList').querySelectorAll('input[type=checkbox]')
    boxes.forEach((box,i) => box.checked = ids.has(devices[i].id))
    boxes[0]?.onchange()
  }
}

function linkTitle(link,byId) {
  const end = (id,port) => (byId.get(id)?.name || 'Gerät fehlt') + (port ? ' · '+port : '')
  return end(link.a,link.port_a)+' ↔ '+end(link.b,link.port_b)
}

async function discoverMap(map) {
  const items = mapDevices(map)
  const targets = items.filter(d => d.port)
  dialog('LLDP erkennen',`<p>Abfrage der Geräte auf dieser Karte über ihre SNMP-Zugänge. Bestehende Verbindungen bleiben erhalten.</p>
    <progress id="jobProgress"></progress><p id="lldpState" role="status"></p>
    <div id="lldpSelection" hidden>${batchPicker}
    <label class="check"><input type="checkbox" id="arrangeAfter">Nach der Übernahme automatisch anordnen</label></div>
    <details id="lldpInfo" hidden><summary></summary><div class="batchScroll"></div></details>
    <div class="actions"><button type="button" id="stopLLDP">Anhalten</button>
    <button class="primary" id="batchStart" disabled>Übernehmen</button></div>`,() => {
    const links = map.links.concat(chosen())
    if (links.length === map.links.length) return
    const arrange = get('arrangeAfter').checked
    changeMap(map,{links,nodes:arrange ? arrangeNodes(map.nodes,links) : map.nodes},arrange)
  })
  modal.classList.add('wide')
  const progress = get('jobProgress')
  const stop = get('stopLLDP')
  const summary = get('lldpState')
  const reports = new Map()
  const errors = []
  let next = 0, stopped = false, chosen = () => []
  progress.max = targets.length || 1
  progress.value = 0
  stop.onclick = () => { stopped = true; stop.disabled = true; stop.textContent = 'Warte auf laufende Abfragen …' }
  function update() {
    summary.textContent = progress.value+' von '+targets.length+' abgefragt · '+(items.length-targets.length)+' ohne SNMP-Zugang'
  }
  update()
  async function worker() {
    while (!stopped && modal.open && progress.isConnected && next < targets.length) {
      const device = targets[next++]
      try {
        const report = await request('/'+device.id+'/lldp','POST',{})
        reports.set(device.id,report)
        if (!report.neighbors.length) errors.push(device.name+' · Keine Nachbarn gemeldet. LLDP und Leserechte prüfen.')
      } catch (error) {
        errors.push(device.name+' · '+(error.status ? error.message : 'Abfrage fehlgeschlagen'))
      }
      progress.value++
      update()
    }
  }
  await Promise.all(Array.from({length:4},worker))
  if (!progress.isConnected || !modal.open) return
  stop.hidden = progress.hidden = true
  const {links,issues,known} = matchNeighbors(items,reports,map.links)
  summary.textContent += ' · '+links.length+' neu · '+known+' bereits erfasst'
  if (!targets.length) summary.textContent = 'Bitte zuerst einen SNMP-Zugang am Gerät oder an seiner Gruppe einrichten.'
  if (errors.length || issues.length) {
    const info = get('lldpInfo')
    info.hidden = false
    info.open = !links.length
    info.querySelector('summary').textContent = 'Hinweise ('+(errors.length+issues.length)+')'
    for (const issue of errors.concat(issues)) info.lastElementChild.append(node('p','batchReport',issue))
  }
  if (!links.length) return
  get('lldpSelection').hidden = false
  get('arrangeAfter').checked = !map.links.length
  const byId = new Map(items.map(d => [d.id,d]))
  const boxes = links.map(link => {
    const label = node('label','check')
    const box = document.createElement('input')
    box.type = 'checkbox'
    box.checked = true
    label.append(box,titled(linkTitle(link,byId),link.sensor ? 'Mit Traffic-Sensor' : 'Ohne Traffic-Sensor'))
    get('batchList').append(label)
    return box
  })
  chosen = () => links.filter((_,i) => boxes[i].checked)
  const all = get('batchAll')
  function count() {
    const total = chosen().length
    all.checked = total === links.length
    all.indeterminate = total > 0 && !all.checked
    get('batchCount').textContent = total+' ausgewählt'
    get('batchStart').disabled = total === 0
  }
  all.onchange = () => { boxes.forEach(box => box.checked = all.checked); count() }
  get('batchList').onchange = count
  count()
}

function editMapLink(map,link) {
  const items = mapDevices(map)
  const byId = new Map(items.map(item => [item.id,item]))
  const editable = account.admin
  const traffic = link && mapTraffic(link,byId)
  dialog(link ? 'Verbindung' : 'Geräte verbinden',`<p id="linkName"></p>
    <div id="linkReading"></div>
    <div id="linkFields"><div class="batchFields">
    <label>Gerät A<select name="a" required></select></label>
    <label>Gerät B<select name="b" required></select></label>
    <label>Anschluss A<input name="port_a" maxlength="256" placeholder="Optional"></label>
    <label>Anschluss B<input name="port_b" maxlength="256" placeholder="Optional"></label></div>
    <label>Traffic-Sensor<select name="sensor"></select></label>
    <small>Der zugeordnete Sensor liefert Portstatus und Datenrate. Ohne ihn bleibt die Verbindung grau.</small>
    <div class="actions"><button type="button" id="removeLink">Entfernen</button>
    <button type="button" id="linkDependency">Alarmabhängigkeit</button>
    <button class="primary">Speichern</button></div></div>`,fields => {
    const a = Number(fields.get('a')), b = Number(fields.get('b'))
    if (a === b) return message(new Error('Bitte zwei verschiedene Geräte wählen.'),get('formError'))
    const entry = {a,b,port_a:fields.get('port_a').trim(),port_b:fields.get('port_b').trim(),sensor:Number(fields.get('sensor')),lldp:!!link?.lldp}
    if (link && mapLinkKey(entry) !== mapLinkKey(link)) entry.lldp = false
    changeMap(map,{links:[...map.links.filter(l => l !== link),entry]})
  })
  const form = get('linkFields').closest('form')
  get('linkFields').hidden = !editable
  if (link) {
    get('linkName').textContent = (link.lldp ? 'LLDP' : 'Manuell')+' · '+linkTitle(link,byId)
    const panel = get('linkReading')
    if (traffic.sensor) {
      const {sensor,device,status,live} = traffic
      const target = sensorLink(device,sensor)
      target.textContent = device.name+' · '+sensorTitle(sensor)+' →'
      panel.append(badge(status),target)
      if (live) panel.append(textElement('small','Empfang '+bandwidth(sensor.incoming)+' · Versand '+bandwidth(sensor.outgoing)+' · Kapazität '+bandwidth(sensor.speed || null)))
    } else panel.append(textElement('small','Kein Traffic-Sensor zugeordnet'))
  }
  if (!editable) return
  const f = form.elements
  for (const device of items) {
    const label = device.name+' · '+device.address
    f.a.add(new Option(label,device.id))
    f.b.add(new Option(label,device.id))
  }
  f.a.value = link?.a || items[0]?.id
  f.b.value = link?.b || items[1]?.id
  f.port_a.value = link?.port_a || ''
  f.port_b.value = link?.port_b || ''
  function update() {
    f.sensor.replaceChildren(new Option('Keine Zuordnung',0))
    for (const id of new Set([Number(f.a.value),Number(f.b.value)])) {
      const device = byId.get(id)
      for (const sensor of device?.sensors || []) {
        if (sensor.kind === 'traffic') f.sensor.add(new Option(device.name+' · '+sensor.label,sensor.id))
      }
    }
  }
  form.oninput = () => {
    get('linkDependency').disabled = true
    get('removeLink').disabled = true
  }
  f.a.onchange = f.b.onchange = update
  update()
  f.sensor.value = link?.sensor || 0
  get('linkDependency').hidden = get('removeLink').hidden = !link
  get('removeLink').onclick = () => {
    if (confirm('Verbindung von dieser Karte entfernen? Die Alarmabhängigkeiten bleiben erhalten.')) changeMap(map,{links:map.links.filter(l => l !== link)})
  }
  get('linkDependency').onclick = () => dependencyDialog(map,link,byId)
}

function dependencyDialog(map,link,byId) {
  dialog('Alarmabhängigkeit einrichten',`<label>Übergeordnetes Gerät<select name="parent"></select></label>
    <label>Überwachter Sensor<select name="source" required></select></label>
    <p id="effect"></p>
    <label class="check"><input name="confirm" type="checkbox" required>Ich bestätige die Änderung der Alarmabhängigkeit.</label>
    <div class="actions"><button class="primary">Übernehmen</button></div>`,fields => {
    const body = {revision:map.revision,parent:Number(fields.get('parent')),child:child.id,source:Number(fields.get('source')),previous:child.dependency || 0,confirm:fields.has('confirm')}
    submitBatch(form,() => templateAPI('/maps/'+map.id+'/dependency','POST',body),() => {
      modal.close()
      refresh()
    })
  })
  const form = get('effect').closest('form')
  const f = form.elements
  let child
  for (const id of [link.a,link.b]) f.parent.add(new Option(byId.get(id).name+' · '+byId.get(id).address,id))
  f.parent.value = mapTraffic(link,byId).device?.id || link.a
  function update() {
    const parent = byId.get(Number(f.parent.value))
    child = byId.get(parent.id === link.a ? link.b : link.a)
    f.source.replaceChildren()
    for (const item of sensorList(parent)) f.source.add(new Option(sensorTitle(item),sourceId(item)))
    if (link.sensor && parent.sensors.some(item => item.id === link.sensor)) f.source.value = link.sensor
    f.confirm.checked = false
    form.querySelector('button').disabled = !f.source.length
    get('effect').textContent = !f.source.length ? 'Bitte zuerst einen Sensor am übergeordneten Gerät anlegen.' :
      'Fällt der Sensor aus, werden Folgealarme für '+child.name+' unterdrückt. Das gilt auch außerhalb dieser Karte.'+
      (child.dependency ? ' Die bisherige Abhängigkeit wird ersetzt.' : '')
  }
  f.parent.onchange = update
  f.source.onchange = () => f.confirm.checked = false
  update()
}

function mapSVG(type,attributes,content) {
  const el = document.createElementNS('http://www.w3.org/2000/svg',type)
  for (const [key,value] of Object.entries(attributes)) el.setAttribute(key,value)
  if (content != null) el.textContent = content
  return el
}

function shortMapText(value,limit) {
  return value.length > limit ? value.slice(0,limit-1)+'…' : value
}

function paintMap(stage,map,byId,readings) {
  const positions = new Map(map.nodes.map(n => [n.device,n]))
  const redraw = new Map(map.nodes.map(n => [n.device,[]]))
  const wires = mapSVG('g',{}), captions = mapSVG('g',{}), hosts = mapSVG('g',{})
  const bundles = new Map()
  for (const [i,link] of map.links.entries()) {
    const key = link.a+':'+link.b
    if (!bundles.has(key)) bundles.set(key,[])
    bundles.get(key).push(i)
  }
  for (const bundle of bundles.values()) {
    bundle.forEach((i,index) => {
      const link = map.links[i], a = positions.get(link.a), b = positions.get(link.b)
      if (!a || !b) return
      const {status,caption} = readings[i]
      const line = mapSVG('path',{class:'mapWire '+status,'data-link':i})
      wires.append(line)
      const label = linkTitle(link,byId)+' · '+caption
      const tag = mapSVG('g',{class:'mapTag '+status,'data-link':i,role:'button',tabindex:0,'aria-label':label})
      tag.append(mapSVG('title',{},label),mapSVG('rect',{x:-53,y:-14,width:106,height:28,rx:14}),mapSVG('text',{y:4,'text-anchor':'middle'},caption))
      function moveLink() {
        const dx = b.x-a.x, dy = b.y-a.y
        const length = Math.hypot(dx,dy) || 1
        const offset = (index-(bundle.length-1)/2)*(Math.abs(dx) > Math.abs(dy) ? 42 : 115)
        const curve = offset + (Math.abs(dy) < 70 && Math.abs(dx) > 400 ? -100 : 0)
        const x = (a.x+b.x)/2 - dy*curve/length, y = (a.y+b.y)/2 + dx*curve/length
        line.setAttribute('d',`M${a.x} ${a.y} Q${2*x-(a.x+b.x)/2} ${2*y-(a.y+b.y)/2} ${b.x} ${b.y}`)
        tag.setAttribute('transform',`translate(${x} ${y})`)
      }
      moveLink()
      redraw.get(link.a).push(moveLink)
      redraw.get(link.b).push(moveLink)
      captions.append(tag)
    })
  }
  for (const n of map.nodes) {
    const d = byId.get(n.device)
    if (!d) continue
    const status = d.blocker ? 'blocked' : deviceState(d)
    const label = d.name+' · '+d.address+' · '+labels[status]
    const group = mapSVG('g',{class:'mapHost '+status,transform:`translate(${n.x} ${n.y})`,'data-device':d.id,tabindex:0,role:'link','aria-label':label})
    group.append(mapSVG('title',{},label),mapSVG('rect',{x:-98,y:-41,width:196,height:82,rx:13}),
      mapSVG('circle',{cx:-79,cy:-19,r:5}),mapSVG('text',{x:-66,y:-14,class:'hostName'},shortMapText(d.name,18)),
      mapSVG('text',{x:-83,y:6},shortMapText(d.address,23)),mapSVG('text',{x:-83,y:26,class:'hostState'},labels[status]))
    const glyph = icon(d.sensors.some(s => s.kind === 'traffic') ? 'topology' : 'server')
    glyph.setAttribute('x',62)
    glyph.setAttribute('y',8)
    glyph.setAttribute('width',19)
    glyph.setAttribute('height',19)
    group.append(glyph)
    redraw.get(d.id).push(() => group.setAttribute('transform',`translate(${n.x} ${n.y})`))
    hosts.append(group)
  }
  stage.replaceChildren(wires,captions,hosts)
  stage.moveNode = id => redraw.get(id).forEach(update => update())
}

function mapControls(stage,map,byId) {
  let view = stage.view
  const zoomLabel = get('mapZoom')
  function show() {
    const w = stage.clientWidth/view.scale, h = stage.clientHeight/view.scale
    stage.setAttribute('viewBox',[view.x-w/2,view.y-h/2,w,h].join(' '))
    zoomLabel.textContent = Math.round(view.scale*100)+' %'
  }
  function fit() {
    const xs = map.nodes.map(n => n.x), ys = map.nodes.map(n => n.y)
    if (!xs.length) {
      stage.view = view = null
      zoomLabel.textContent = '–'
      return
    }
    const left = Math.min(...xs), right = Math.max(...xs), top = Math.min(...ys), bottom = Math.max(...ys)
    const extra = map.links.some(l => {
      const a = positions.get(l.a), b = positions.get(l.b)
      return a && b && a.y === b.y && Math.abs(a.x-b.x)>400
    }) ? 100 : 0
    stage.view = view = {x:(left+right)/2,y:(top+bottom-extra)/2,scale:Math.min(1.15,stage.clientWidth/(right-left+262),stage.clientHeight/(bottom-top+180+extra))}
    show()
  }
  function zoom(factor,x=0,y=0) {
    if (!view) return
    const scale = Math.min(3,Math.max(.001,view.scale*factor))
    view.x += x*(1/view.scale-1/scale)
    view.y += y*(1/view.scale-1/scale)
    view.scale = scale
    show()
  }
  const positions = new Map(map.nodes.map(n => [n.device,n]))
  get('mapPlus').onclick = () => zoom(1.25)
  get('mapMinus').onclick = () => zoom(.8)
  get('mapFit').onclick = fit
  stage.onwheel = e => {
    e.preventDefault()
    const bounds = stage.getBoundingClientRect()
    zoom(e.deltaY < 0 ? 1.15 : 1/1.15,e.clientX-bounds.left-bounds.width/2,e.clientY-bounds.top-bounds.height/2)
  }
  function open(target) {
    if (target?.dataset.device) choose(Number(target.dataset.device))
    if (target?.dataset.link != null) editMapLink(map,map.links[Number(target.dataset.link)])
  }
  stage.onkeydown = e => {
    if (e.key === 'Enter' || e.key === ' ') {
      e.preventDefault()
      open(e.target)
    }
  }
  stage.onpointerdown = e => {
    if (e.button || !view || mapPointer || mapSaving) return
    const target = e.target.closest('[data-device],[data-link]')
    const point = account.admin && target?.dataset.device ? positions.get(Number(target.dataset.device)) : null
    mapPointer = {id:e.pointerId,x:e.clientX,y:e.clientY,target,point,start:{...(point || view)}}
    stage.setPointerCapture(e.pointerId)
  }
  stage.onpointermove = e => {
    const p = mapPointer
    if (!p || p.id !== e.pointerId) return
    const x = e.clientX-p.x,y = e.clientY-p.y
    if (!p.moved && Math.hypot(x,y)<5) return
    p.moved = true
    if (p.point) {
      p.point.x = Math.round(p.start.x+x/view.scale)
      p.point.y = Math.round(p.start.y+y/view.scale)
      stage.moveNode(p.point.device)
    } else {
      view.x = p.start.x-x/view.scale
      view.y = p.start.y-y/view.scale
      show()
    }
  }
  stage.onpointerup = e => {
    const p = mapPointer
    if (!p || p.id !== e.pointerId) return
    mapPointer = null
    if (!p.moved) open(p.target)
    else if (p.point) changeMap(map,{})
  }
  stage.onlostpointercapture = stage.onpointercancel = e => {
    const p = mapPointer
    if (!p || p.id !== e.pointerId) return
    mapPointer = null
    if (p.point) {
      Object.assign(p.point,p.start)
      stage.moveNode(p.point.device)
    }
  }
  stage.resize = fit
  if (view) show()
  else fit()
}

let mapObserver
function drawMaps(board) {
  get('filters').hidden = get('openAlerts').hidden = get('inventoryTools').hidden = true
  get('pageName').textContent = get('path').textContent = pages.maps
  const id = Number(location.hash.split('/')[1])
  const map = networkMaps.find(entry => entry.id === id) || networkMaps[0]
  const admin = account.admin
  const subtitle = get('subtitle')
  if (!map) {
    mapObserver?.disconnect()
    board.replaceChildren()
    subtitle.textContent = 'Geräte und Verbindungen im Überblick'
    const panel = empty('topology','Noch keine Netzwerkkarten',admin ? devices.length ? 'Wähle Geräte aus und übernimm Verbindungen per LLDP oder lege sie selbst an.' : 'Lege zuerst Geräte an.' : 'Administratoren können Netzwerkkarten anlegen.')
    if (admin) {
      const button = alertButton(devices.length ? 'Neue Karte' : 'Gerät hinzufügen',devices.length ? () => editMap(null) : addDevice)
      button.className = 'primary'
      panel.append(button)
    }
    board.append(panel)
    return
  }
  if (id !== map.id) history.replaceState(null,'','#maps/'+map.id)
  const byId = new Map(mapDevices(map).map(d => [d.id,d]))
  const readings = map.links.map(l => mapTraffic(l,byId))
  const failures = readings.filter(r => r.status === 'failed').length
  subtitle.textContent = map.nodes.length+(map.nodes.length === 1 ? ' Gerät' : ' Geräte')+' · '+map.links.length+(map.links.length === 1 ? ' Verbindung' : ' Verbindungen')+' · '+failures+' mit Fehler'
  let stage = get('mapStage')
  if (!stage || stage.dataset.map !== String(map.id)) {
    board.innerHTML = `<section class="networkPanel">
      <div class="mapToolbar"><select id="mapSelect" aria-label="Netzwerkkarte"></select>
      <div class="tools" id="mapActions" hidden>
      <button id="newMap">Neue Karte</button><button id="editMap">Bearbeiten</button>
      <button id="mapArrange">Anordnen</button><button id="newLink">Verbinden</button>
      <button id="scanMap" class="primary">LLDP erkennen</button></div></div>
      <div class="mapCanvas"><svg id="mapStage" aria-label="Interaktive Netzwerkkarte"></svg>
      <div id="mapTools"><button id="mapMinus" aria-label="Verkleinern">−</button><span id="mapZoom"></span>
      <button id="mapPlus" aria-label="Vergrößern">+</button><button id="mapFit">Einpassen</button></div></div>
      <div id="mapLegend"></div></section>
      <details class="networkPanel" id="mapConnections"><summary></summary><div id="mapRows"></div></details>`
    stage = get('mapStage')
    stage.dataset.map = map.id
    mapObserver?.disconnect()
    mapObserver = new ResizeObserver(() => stage.isConnected && stage.resize?.())
    mapObserver.observe(stage)
    for (const status of ['ok','warn','failed','emptyDevice']) get('mapLegend').append(badge(status))
    get('mapLegend').append(textElement('small',admin ? 'Geräte ziehen oder anklicken · Verbindung antippen für Details' : 'Gerät oder Verbindung für Details auswählen'))
  }
  const menu = get('mapSelect')
  menu.replaceChildren(...networkMaps.map(entry => new Option(entry.name,entry.id)))
  menu.value = map.id
  menu.onchange = () => { location.hash = '#maps/'+menu.value }
  get('mapActions').hidden = !admin
  if (admin) {
    get('newMap').onclick = () => editMap(null)
    get('editMap').onclick = () => editMap(map)
    get('newLink').disabled = map.nodes.length < 2
    get('newLink').onclick = () => editMapLink(map,null)
    get('scanMap').disabled = !map.nodes.length
    get('scanMap').onclick = () => discoverMap(map)
    get('mapArrange').disabled = !map.nodes.length
    get('mapArrange').onclick = () => {
      if (confirm('Alle Geräte dieser Karte neu anordnen? Die bisherigen Positionen werden ersetzt.')) changeMap(map,{nodes:arrangeNodes(map.nodes,map.links)},true)
    }
  }
  paintMap(stage,map,byId,readings)
  if (!map.nodes.length) subtitle.textContent = admin ? 'Über Bearbeiten Geräte zur Karte hinzufügen' : 'Diese Karte enthält keine Geräte.'
  mapControls(stage,map,byId)
  const list = get('mapConnections')
  list.querySelector('summary').textContent = 'Verbindungen ('+map.links.length+')'
  const rows = get('mapRows')
  function renderRows() {
    rows.replaceChildren()
    if (!list.open) return
    map.links.forEach((link,i) => {
      const {sensor,caption,device,live,status} = readings[i]
      const row = alertButton('',() => editMapLink(map,link))
      row.className = 'mapRow'
      const detail = sensor ? device.name+' · '+sensor.label+(live ? ' · ↓ '+bandwidth(sensor.incoming)+' · ↑ '+bandwidth(sensor.outgoing)+' · Kapazität '+bandwidth(sensor.speed || null) : '') : 'Kein Traffic-Sensor'
      row.append(titled(linkTitle(link,byId),(link.lldp ? 'LLDP' : 'Manuell')+' · '+detail),node('span','badge '+status,caption),icon('next'))
      rows.append(row)
    })
  }
  list.ontoggle = renderRows
  list.hidden = !map.links.length
  renderRows()
}
