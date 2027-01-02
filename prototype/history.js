const periods = {
  1:'1 Std.',24:'24 Std.',168:'7 Tage',720:'30 Tage',8760:'1 Jahr',43800:'5 Jahre'
}
const resolutions = {
  5:'5 Sekunden',300:'5 Minuten',1800:'30 Minuten',3600:'1 Stunde',86400:'1 Tag'
}
let cachedHistory = null

function rangeButtons() {
  const buttons = Object.entries(periods).map(([value,label]) =>
    `<button id="period-${value}" data-hours="${value}" aria-pressed="${hours === Number(value)}">${label}</button>`)
  return `<div class="ranges periods" role="group" aria-label="Zeitraum">${buttons.join('')}</div>`
}

async function loadHistory(device,sensor) {
  const suffix = sensor.kind ? '&sensor=' + sensor.id : ''
  const path = `/${device.id}/history?hours=${hours}${suffix}`
  const key = path + ':' + sourceId(sensor)
  const cached = cachedHistory
  if (cached?.key === key && cached.stamp === sensor.at && Date.now()-cached.loaded < 60000) return cached.data
  const data = await request(path)
  cachedHistory = {key,stamp:sensor.at,loaded:Date.now(),data}
  return data
}

function chartChannels(kind,view,metric) {
  if (!kind) return [metric]
  if (kind !== 'traffic') return ['incoming']
  if (view === 'errors') return ['inErrors','outErrors']
  if (view === 'discards') return ['inDiscards','outDiscards']
  return ['incoming','outgoing']
}

function chartSeries(points,key,divisor) {
  let total = 0
  let count = 0
  let low = Infinity
  let high = -Infinity
  const samples = points.map(row => {
    if (row[key] == null || !divisor) return null
    const mean = row[key] / divisor
    const min = (row.min?.[key] ?? row[key]) / divisor
    const max = (row.max?.[key] ?? row[key]) / divisor
    const n = row.count?.[key] ?? 1
    total += mean * n
    count += n
    low = Math.min(low,min)
    high = Math.max(high,max)
    return {mean,min,max}
  })
  return {samples,summary:count ? {min:low,max:high,mean:total/count} : null}
}

function seriesPaths(series,times,x,y,gap,index) {
  const lines = []
  const bands = []
  let previous
  for (let i=0;i<times.length;i++) {
    const sample = series.samples[i]
    if (!sample) {
      previous = null
      continue
    }
    const position = x(times[i])
    const connected = previous && times[i]-previous.time<=gap
    const upper = position + ',' + y(sample.max)
    const lower = position + ',' + y(sample.min)
    const value = position + ',' + y(sample.mean)
    if (sample.max !== sample.min || connected && previous.upper !== previous.lower) {
      if (connected) bands.push(`M${previous.upper}L${upper} ${lower} ${previous.lower}Z`)
      else bands.push(`M${upper}L${lower}`)
    }
    lines.push(connected ? 'L' + value : 'M' + value + 'l0 .02')
    previous = {time:times[i],upper,lower}
  }
  return `<g class="curve channel${index}">
    <path class="envelope" d="${bands.join('')}" vector-effect="non-scaling-stroke"/>
    <path class="mean" d="${lines.join('')}" vector-effect="non-scaling-stroke"/>
    </g>`
}

function historyDate(time,step) {
  const options = step >= 86400 ? {dateStyle:'medium',timeZone:'UTC'} :
    {dateStyle:'medium',timeStyle:step < 60 ? 'medium' : 'short'}
  return new Date(time).toLocaleString('de-DE',options) + (step >= 86400 ? ' UTC' : '')
}

function axisDate(time,period) {
  const options = period === 43800 ? {month:'short',year:'numeric',timeZone:'UTC'} :
    period === 8760 ? {month:'short',year:'2-digit'} :
    period >= 168 ? {day:'2-digit',month:'2-digit'} : {hour:'2-digit',minute:'2-digit'}
  return new Date(time).toLocaleString('de-DE',options)
}

let activeChart

function graph(data,interval,kind,customUnit,view = 'rate',speed = 0) {
  activeChart = null
  const traffic = kind === 'traffic'
  const keys = chartChannels(kind,view,metric)
  let unit = customUnit || (kind ? '' : metric === 'avg' ? 'ms' : '%')
  let divisor = kind === 'uptime' && unit === 'h' ? 3600 : 1
  if (traffic && view === 'rate') {
    const peak = data.points.reduce((peak,row) => Math.max(peak,row.max?.incoming || 0,row.max?.outgoing || 0),0)
    const scale = peak >= 1e9 ? 3 : peak >= 1e6 ? 2 : peak >= 1000 ? 1 : 0
    divisor = 1000 ** scale
    unit = ['bit/s','kbit/s','Mbit/s','Gbit/s'][scale]
  } else if (traffic && view === 'usage') divisor = speed / 100
  const series = keys.map(key => chartSeries(data.points,key,divisor))
  const valid = series.map(line => line.summary).filter(Boolean)
  if (!valid.length) return '<div class="empty">Noch keine Messwerte für diesen Zeitraum.</div>'
  const start = Date.parse(data.from)
  const end = Date.parse(data.now)
  const span = end-start
  const times = data.points.map(row => Date.parse(row.at))
  const gap = (hours > 168 ? data.step * 1.5 : Math.max(interval * 2.2,data.step * 2)) * 1000
  const low = Math.min(0,...valid.map(value => value.min)) * 1.05
  const high = Math.max(unit === '%' ? 100 : .001,...valid.map(value => value.max * (unit === '%' ? 1 : 1.08)))
  const x = time => Math.round((time-start) / span * 90000) / 100
  const y = value => Math.round(17200 * (high-value) / (high-low)) / 100
  const paths = series.map((line,i) => seriesPaths(line,times,x,y,gap,i)).join('')
  const ticks = [0,.25,.5,.75,1].map(f => '<span>' + axisDate(start+f*span,hours) + '</span>')
  activeChart = {series,times,start,span,unit,step:data.step,x,gap,index:null}
  const labels = traffic ? ['Empfang','Versand'] : [!kind && metric === 'loss' ? 'Paketverlust' : kind === 'tcp' ? 'Verbindungszeit' : !kind || kind === 'dns' ? 'Antwortzeit' : 'Messwert']
  const rows = labels.map((label,i) => `<tr class="channel${i}"><th scope="row">${label}</th>
    ${['min','mean','max'].map(key => `<td>${format(series[i].summary?.[key],unit)}</td>`).join('')}</tr>`)
  return `<div class="historyLegend">
      <span class="lineKey">Mittelwert</span><span class="bandKey">Minimum bis Maximum</span>
      <span>Intervall · ${resolutions[data.step]}</span>
    </div>
    <div class="chart">
      <div class="scale"><span>${format(high,unit)}</span><span>${format((high+low)/2,unit)}</span><span>${format(low,unit)}</span></div>
      <svg id="historyPlot" viewBox="0 0 900 172" preserveAspectRatio="none" tabindex="0" role="group" aria-label="Messverlauf. Mit den Pfeiltasten Messwerte auswählen, mit Escape zurück zur Gesamtansicht.">
        <path d="M0 0H900 M0 86H900 M0 172H900" stroke="var(--line)" stroke-dasharray="4 4"/>
        ${paths}<path class="cursor" d="" vector-effect="non-scaling-stroke"/>
      </svg>
      <div class="time">${ticks.join('')}</div>
    </div>
    <div class="historyStats" aria-live="polite" aria-atomic="true">
      <div class="historyCaption"><strong id="periodLabel">Gesamter Zeitraum</strong>
        <button type="button" id="resetPeriod" hidden>Gesamtwerte</button></div>
      <table aria-labelledby="periodLabel"><thead><tr><th>Kanal</th><th>Minimum</th><th>Mittelwert</th><th>Maximum</th></tr></thead>
      <tbody>${rows.join('')}</tbody></table>
    </div>`
}

function nearestTime(times,target) {
  let left = 0
  let right = times.length - 1
  while (left < right) {
    const middle = Math.floor((left+right)/2)
    if (times[middle] < target) left = middle+1
    else right = middle
  }
  return left > 0 && target-times[left-1] < times[left]-target ? left-1 : left
}

function inspectPoint(index) {
  const chart = activeChart
  if (!chart || chart.index === index) return
  chart.index = index
  const all = index == null
  const time = chart.times[index]
  get('periodLabel').textContent = all ? 'Gesamter Zeitraum' : historyDate(time,chart.step)
  get('resetPeriod').hidden = all
  get('detail').querySelector('.cursor').setAttribute('d',all ? '' : 'M' + chart.x(time) + ' 0V172')
  const rows = get('detail').querySelectorAll('.historyStats tbody tr')
  chart.series.forEach((line,i) => {
    const value = all ? line.summary : line.samples[index]
    for (const [j,key] of ['min','mean','max'].entries()) rows[i].cells[j+1].textContent = format(value?.[key],chart.unit)
  })
}

function setupHistory() {
  const detail = get('detail')
  const point = event => {
    const svg = event.target.closest('.chart svg')
    if (!activeChart || !svg) return
    const bounds = svg.getBoundingClientRect()
    const time = activeChart.start + (event.clientX-bounds.left)/bounds.width * activeChart.span
    const i = nearestTime(activeChart.times,time)
    inspectPoint(Math.abs(time-activeChart.times[i]) <= Math.max(activeChart.gap,activeChart.span*0.012) ? i : null)
  }
  detail.addEventListener('pointermove',event => {
    if (event.pointerType === 'mouse') point(event)
  })
  detail.addEventListener('pointerout',event => {
    if (event.pointerType === 'mouse' && event.target.matches('.chart svg')) inspectPoint(null)
  })
  detail.addEventListener('click',event => {
    if (event.target.id === 'resetPeriod') inspectPoint(null)
    else point(event)
  })
  detail.addEventListener('keydown',event => {
    if (!activeChart || !event.target.matches('.chart svg')) return
    const last = activeChart.times.length-1
    const index = activeChart.index
    if (event.key === 'ArrowLeft') inspectPoint(index == null ? last : Math.max(0,index-1))
    else if (event.key === 'ArrowRight') inspectPoint(index == null ? 0 : Math.min(last,index+1))
    else if (event.key === 'Escape') inspectPoint(null)
    else return
    event.preventDefault()
  })
}
