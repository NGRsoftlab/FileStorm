(() => {
  const get = id => document.getElementById(id);
  const colors = ['#2165cf', '#17815b', '#b45309'];
  const specs = [
    {id:'cpu', title:'CPU', fields:[['cpu','Загрузка','%']], issues:['cpu']},
    {id:'memory', title:'Оперативная память', fields:[['memory_used','Использовано','ГиБ'],['memory_available','Доступно','ГиБ'],['process_memory','Генератор RSS','ГиБ']], issues:['memory','process']},
    {id:'io', title:'Дисковый ввод-вывод', fields:[['read_mb','Чтение','МиБ/с'],['write_mb','Запись','МиБ/с']], issues:['disk']},
    {id:'latency', title:'Задержка диска', fields:[['read_ms','Чтение','мс'],['write_ms','Запись','мс'],['queue','Очередь','операций','right']], issues:['disk','latency']},
    {id:'space', title:'Свободное место', fields:[['free_gb','Свободно','ГиБ'],['free_percent','Доля','%','right']], issues:['space']},
    {id:'generation', title:'Фактическая генерация', fields:[['files_per_minute','Факт','файл/мин'],['target','План','файл/мин'],['generated_mb','Объём','МиБ/с','right']], issues:[]},
  ];
  const charts = new Map();
  let history = [], active = false, pending = false, timer;
  const fmt = value => value == null ? '—' : new Intl.NumberFormat('ru-RU',{maximumFractionDigits:2}).format(value);
  const clock = value => new Date(value).toLocaleTimeString('ru-RU', {hour:'2-digit',minute:'2-digit',second:'2-digit'});

  for (const spec of specs) {
    const section = document.createElement('section');
    section.className = 'machine-chart';
    const title = document.createElement('h3'); title.textContent = spec.title;
    const values = document.createElement('div'); values.id = `values-${spec.id}`; values.className = 'chart-values';
    for (const [index, field] of spec.fields.entries()) {
      const value = document.createElement('span'); value.style.setProperty('--series', colors[index]);
      value.dataset.field = field[0]; values.append(value);
    }
    const frame = document.createElement('div'); frame.className = 'chart-frame';
    const canvas = document.createElement('canvas'); canvas.id = `chart-${spec.id}`;
    canvas.setAttribute('role','img'); canvas.setAttribute('aria-label',spec.title);
    frame.append(canvas);
    const note = document.createElement('p'); note.id = `note-${spec.id}`; note.className='machine-note';
    section.append(title,values,frame,note); get('machineCharts').append(section);
  }

  function render() {
    if (!active) return;
    const end = Date.now(), start = end - Number(get('machinePeriod').value)*1000;
    const samples = history.filter(sample => new Date(sample.time).getTime() >= start);
    const last = history.at(-1);
    for (const spec of specs) {
      const values = get(`values-${spec.id}`).children;
      spec.fields.forEach(([key,label,unit], index) => { values[index].textContent = `${label}: ${fmt(last?.[key])} ${unit}`; });
      const notes = spec.issues.map(key => last?.issues?.[key]).filter(Boolean);
      if (spec.id === 'space' && last) notes.push(last.output_path);
      if (spec.id === 'io' && last?.device) notes.push(last.device);
      if (spec.id === 'latency' && !notes.length && last?.read_ms == null && last?.write_ms == null) notes.push('Нет завершённых операций за интервал');
      get(`note-${spec.id}`).textContent = notes.join(' · ');
      let chart = charts.get(spec.id);
      if (!chart) {
        const scales = {
          x:{type:'linear',min:start,max:end,grid:{display:false},ticks:{maxTicksLimit:4,maxRotation:0,callback:clock}},
          y:{beginAtZero:true,title:{display:true,text:spec.fields[0][2]},ticks:{maxTicksLimit:4}},
        };
        const right = spec.fields.find(field => field[3]);
        if (right) scales.right={position:'right',beginAtZero:true,grid:{drawOnChartArea:false},title:{display:true,text:right[2]},ticks:{maxTicksLimit:4}};
        if (spec.id==='cpu') scales.y.max=100;
        if (spec.id==='space') scales.right.max=100;
        chart = new Chart(get(`chart-${spec.id}`), {
          type:'line',
          data:{datasets:spec.fields.map(([key,label,unit,axis],index) => ({label:`${label}, ${unit}`,data:[],borderColor:colors[index],backgroundColor:colors[index],borderWidth:1.7,pointRadius:0,pointHitRadius:8,spanGaps:false,yAxisID:axis || 'y',borderDash:key==='target'?[5,4]:[]}))},
          options:{responsive:true,maintainAspectRatio:false,animation:false,parsing:false,normalized:true,interaction:{mode:'index',intersect:false},plugins:{legend:{display:false},tooltip:{callbacks:{title:items=>clock(items[0]?.parsed.x)}}},scales},
        });
        charts.set(spec.id,chart);
      }
      spec.fields.forEach(([key], index) => {
        // Insert a gap after a suspended server instead of interpolating missing time.
        const points=[];
        samples.forEach((sample,i) => {
          const time=new Date(sample.time).getTime();
          if (i && time-new Date(samples[i-1].time).getTime()>15000) points.push({x:time-1,y:null});
          points.push({x:time,y:sample[key]});
        });
        chart.data.datasets[index].data=points;
      });
      chart.options.scales.x.min=start; chart.options.scales.x.max=end;
      chart.update('none');
    }
  }

  async function refresh() {
    if (!active || pending) return;
    clearTimeout(timer); pending=true;
    try {
      const response=await fetch('/api/v1/monitoring/machine',{cache:'no-store',signal:AbortSignal.timeout(10000)});
      if (!response.ok) throw new Error(String(response.status));
      const data=await response.json(); history=data.samples;
      get('machineScope').textContent=data.scope;
      const last=history.at(-1);
      const stale=last && Date.now()-new Date(last.time).getTime()>20000;
      get('machineSync').textContent=last ? `${stale?'Нет свежих данных':'Обновлено'} ${clock(last.time)}` : 'Ожидание первого измерения…';
      get('machineSync').classList.toggle('stale',Boolean(stale));
      render();
    } catch {
      get('machineSync').textContent='Нет связи · показаны последние данные';
      get('machineSync').classList.add('stale');
    } finally { pending=false; if(active) timer=setTimeout(refresh,5000); }
  }

  function select(machine) {
    active=machine;
    for (const [id,selected] of [['tasks',!machine],['machine',machine]]) {
      get(`${id}Tab`).setAttribute('aria-selected',String(selected));
      get(`${id}Tab`).tabIndex=selected?0:-1;
      get(`${id}Panel`).hidden=!selected;
    }
    get('refreshTasks').hidden=machine;
    try { localStorage.setItem('filegen-monitor-tab',machine?'machine':'tasks'); } catch {}
    clearTimeout(timer);
    if(machine) { render(); refresh(); }
  }
  ['tasks','machine'].forEach(id => {
    get(`${id}Tab`).addEventListener('click',()=>select(id==='machine'));
    get(`${id}Tab`).addEventListener('keydown',event=>{
      if (!['ArrowLeft','ArrowRight','Home','End'].includes(event.key)) return;
      event.preventDefault();
      const machine=event.key==='Home'?false:event.key==='End'?true:!active;
      select(machine); get(machine?'machineTab':'tasksTab').focus();
    });
  });
  get('machinePeriod').addEventListener('change',()=>{
    try {localStorage.setItem('filegen-monitor-period',get('machinePeriod').value);} catch {}
    render();
  });
  let initial=false;
  try {
    initial=localStorage.getItem('filegen-monitor-tab')==='machine';
    const period=localStorage.getItem('filegen-monitor-period');
    if(['300','900','3600'].includes(period)) get('machinePeriod').value=period;
  } catch {}
  select(initial);
})();
