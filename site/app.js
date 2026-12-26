const $ = (id) => document.getElementById(id);
const build = document.documentElement.dataset.build;
const calm = matchMedia('(prefers-reduced-motion: reduce)');
const pad = (n) => String(n).padStart(2, '0');
const hhmm = (minutes) => `${pad(Math.floor(minutes / 60))}:${pad(minutes % 60)}`;
const dayName = (d) => `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;

// ---- Drawing ---------------------------------------------------------------

// Pool hands jobs to a few workers. A picture is a pure function of its spec,
// so its tiles can be drawn anywhere, in any order.
class Pool {
  constructor(size) {
    this.size = size;
    this.idle = [];
    this.queue = [];
  }

  async start() {
    const module = await WebAssembly.compileStreaming(fetch(`mainichigo.wasm?${build}`))
      .catch(async () => WebAssembly.compile(await (await fetch(`mainichigo.wasm?${build}`)).arrayBuffer()));
    const glue = new URL(`wasm_exec.js?${build}`, location.href).href;
    const boot = async () => {
      const worker = new Worker(`worker.js?${build}`);
      const styles = await this.call(worker, { call: 'start', module, glue });
      this.idle.push(worker);
      this.next();
      return styles;
    };
    // One is enough to begin with; the others join when they are ready.
    const first = boot();
    first.then(() => { for (let i = 1; i < this.size; i++) boot(); });
    return first;
  }

  call(worker, message) {
    return new Promise((done, fail) => {
      worker.onmessage = ({ data }) => ('error' in data ? fail(new Error(data.error)) : done(data.value));
      worker.onerror = (e) => fail(new Error(e.message));
      worker.postMessage(message);
    });
  }

  // run resolves to undefined if the job is no longer wanted when its turn comes.
  run(message, wanted = () => true) {
    return new Promise((done, fail) => {
      this.queue.push({ message, wanted, done, fail });
      this.next();
    });
  }

  next() {
    while (this.queue.length && this.idle.length) {
      const job = this.queue.shift();
      if (!job.wanted()) {
        job.done();
        continue;
      }
      const worker = this.idle.pop();
      this.call(worker, job.message).then(job.done, job.fail).finally(() => {
        this.idle.push(worker);
        this.next();
      });
    }
  }
}

const pool = new Pool(Math.min(4, Math.max(1, (navigator.hardwareConcurrency || 2) - 1)));

// View keeps one canvas up to date with the latest spec it was given.
class View {
  constructor(canvas, { limit, onInfo = () => {}, onRough }) {
    this.canvas = canvas;
    this.ctx = canvas.getContext('2d');
    this.limit = limit; // most pixels worth drawing
    this.onInfo = onInfo;
    this.onRough = onRough;
    this.took = {}; // milliseconds to draw everything, by style and size
    new ResizeObserver(() => this.spec && this.show(this.spec)).observe(canvas);
  }

  size() {
    const { clientWidth: w, clientHeight: h } = this.canvas;
    const scale = Math.min(window.devicePixelRatio || 1, Math.sqrt(this.limit / Math.max(1, w * h)));
    return { W: Math.max(1, Math.round(w * scale)), H: Math.max(1, Math.round(h * scale)) };
  }

  async show(spec) {
    this.spec = this.coming = spec;
    if (this.busy) return;
    this.busy = true;
    try {
      while (this.coming) {
        const next = this.coming;
        this.coming = null;
        await this.paint(next);
      }
    } finally {
      this.busy = false;
    }
  }

  async paint(want) {
    const { W, H } = this.size();
    const spec = JSON.stringify({ ...want, W, H });
    if (spec === this.shown) return;
    const plan = await pool.run({ call: 'plan', old: this.shown, spec });
    this.onInfo(plan, want);
    const latest = () => !this.coming;

    if (this.canvas.width !== W || this.canvas.height !== H) {
      this.canvas.width = W;
      this.canvas.height = H;
      this.shown = null;
    }
    const area = plan.Areas.reduce((sum, [, , w, h]) => sum + w * h, 0);
    const whole = area > W * H / 4;
    const kind = `${plan.Style} ${W}x${H}`;
    const quick = !this.onRough && this.took[kind] < 50;
    if (whole && !quick && W * H > 150000) {
      // Something rough at once, then the real thing.
      const w = Math.ceil(W / 4), h = Math.ceil(H / 4);
      const pixels = new Uint8ClampedArray(w * h * 4);
      const bands = this.tiles(JSON.stringify({ ...want, W: w, H: h }), [[0, 0, w, h]], 8000);
      for (const t of await Promise.all(bands)) pixels.set(t.image.data, t.y * w * 4);
      const rough = await createImageBitmap(new ImageData(pixels, w, h));
      this.ctx.imageSmoothingQuality = 'high';
      this.ctx.drawImage(rough, 0, 0, W, H);
      this.shown = null;
      this.onRough?.(pixels, w, h);
    }

    const start = performance.now();
    const tiles = await Promise.all(this.tiles(spec, plan.Areas, 40000, whole && !quick ? latest : undefined));
    if (tiles.includes(undefined)) return; // overtaken by a newer picture
    if (whole) this.took[kind] = performance.now() - start;
    await this.fade(tiles, whole ? 250 : 700);
    this.shown = spec;
  }

  // tiles has some areas drawn, about so many pixels at a time.
  tiles(spec, areas, pixels, wanted) {
    const jobs = [];
    for (const [x, y, w, h] of areas) {
      const rows = Math.max(8, Math.ceil(pixels / w));
      for (let at = 0; at < h; at += rows) {
        const tile = { x, y: y + at, w, h: Math.min(rows, h - at) };
        jobs.push(pool.run({ call: 'draw', spec, ...tile }, wanted)
          .then((data) => data && { ...tile, image: new ImageData(data, tile.w, tile.h) }));
      }
    }
    return jobs;
  }

  // fade mixes tiles in over some milliseconds, or at once if there is no time.
  async fade(tiles, length) {
    if (this.canvas.width > 1 && !calm.matches && !document.hidden) {
      const bitmaps = await Promise.all(tiles.map((t) => createImageBitmap(t.image)));
      const start = performance.now();
      for (let done = 0; !this.coming;) {
        const t = Math.min(1, (await new Promise(requestAnimationFrame) - start) / length);
        if (t >= 1) break;
        const goal = Math.max(0, t * t * (3 - 2 * t));
        this.ctx.globalAlpha = (goal - done) / (1 - done);
        bitmaps.forEach((b, i) => this.ctx.drawImage(b, tiles[i].x, tiles[i].y));
        done = goal;
      }
      this.ctx.globalAlpha = 1;
    }
    for (const t of tiles) this.ctx.putImageData(t.image, t.x, t.y);
  }
}

// moment is a time of day today, as the renderer wants to hear it.
function moment(minutes) {
  const d = new Date();
  if (minutes != null) d.setHours(0, minutes, 0, 0);
  return { Time: d.getTime(), Offset: -d.getTimezoneOffset(), Zone: Intl.DateTimeFormat().resolvedOptions().timeZone || '' };
}

// ---- The game at the top ---------------------------------------------------

const hero = {
  day: null, sgf: '', scrub: null, timer: 0,

  view: new View($('board'), {
    limit: 3.2e6,
    onInfo(info) {
      const over = info.Move >= info.Total;
      const text = over ? `${info.Total} moves. ${info.Result}` : `Move ${info.Move} of ${info.Total}`;
      $('count').textContent = hero.scrub == null ? text : `${hhmm(hero.scrub)}. ${text}`;
      clearTimeout(hero.timer);
      if (hero.scrub == null) {
        const wait = info.Next ? info.Next - Date.now() + 50 : 60000;
        hero.timer = setTimeout(() => hero.draw(), Math.min(60000, Math.max(200, wait)));
      }
    },
    onRough(pixels, w, h) {
      // White paper needs dark words on it. Look at where the words are.
      let sum = 0, n = 0;
      for (let y = Math.floor(h * (w > h ? 0.2 : 0.7)); y < h * 0.9; y += 3) {
        for (let x = Math.floor(w * 0.05); x < w * 0.25; x += 3, n++) {
          const i = (y * w + x) * 4;
          sum += pixels[i] * 0.3 + pixels[i + 1] * 0.59 + pixels[i + 2] * 0.11;
        }
      }
      $('top').dataset.ground = sum / n > 135 ? 'light' : 'dark';
      $('board').classList.add('ready');
    },
  }),

  // Leave room for the words: beside the board, or below it on a phone.
  placement() {
    const { clientWidth: w, clientHeight: h } = $('board');
    const wide = w > h * 1.15;
    const at = wide ? { x: 0.2, y: -0.01 } : { x: 0, y: -0.28 };
    return { styles: { classic: wide ? at : { ...at, size: 0.8, vignette: 0.6 }, ink: at, relief: at, kaya: { ...at, size: wide ? 1 : 0.84 } } };
  },

  draw() {
    if (!this.sgf) return;
    if (this.scrub == null) {
      const d = new Date();
      $('clock').value = d.getHours() * 60 + d.getMinutes();
      if (this.today && this.today !== dayName(d)) return route(); // midnight
    }
    this.view.show({ SGF: this.sgf, Themes: [this.day.theme, this.placement()], ...moment(this.scrub) });
  },
};

$('clock').addEventListener('input', () => {
  hero.scrub = Number($('clock').value);
  $('live').hidden = false;
  hero.draw();
});
$('live').addEventListener('click', () => {
  hero.scrub = null;
  $('live').hidden = true;
  hero.draw();
});
document.addEventListener('visibilitychange', () => { if (!document.hidden) hero.draw(); });

// ---- Days ------------------------------------------------------------------

const days = fetch('days.json').then((r) => r.json());
const longDate = (day) => new Date(`${day}T12:00`).toLocaleDateString('en', { weekday: 'long', day: 'numeric', month: 'long' });

async function route() {
  const list = await days;
  const today = dayName(new Date());
  const asked = location.hash.slice(1);
  const day = list.find((d) => d.day === asked) || list.find((d) => d.day <= today) || list.at(-1);
  hero.today = asked === day.day ? null : today;

  $('title').textContent = day.title;
  $('players').textContent = day.title === day.players ? [day.event, day.played].filter(Boolean).join(', ').replace('..', ' to ') : day.players;
  $('story-title').textContent = day.day === today ? "Today's game" : longDate(day.day);
  $('facts').textContent = [day.players, day.event, day.played].filter(Boolean).join(', ').replace('..', ' to ');
  $('note').replaceChildren(...(day.note || '').split(/\n\s*\n/).filter(Boolean).map((text) => {
    const p = document.createElement('p');
    p.textContent = text;
    return p;
  }));
  $('record').href = `days/${day.day}.sgf`;

  $('past').replaceChildren(...list.filter((d) => d.day < today || (d.day === today && day.day !== today)).slice(0, 9).map((d) => {
    const li = document.createElement('li');
    const a = document.createElement('a');
    a.href = `#${d.day}`;
    const img = new Image(192, 120);
    img.src = `days/${d.day}.jpg`;
    img.alt = '';
    img.loading = 'lazy';
    const date = document.createElement('time');
    date.dateTime = d.day;
    date.textContent = d.day === today ? 'Today' : longDate(d.day);
    const name = document.createElement('span');
    name.textContent = d.title;
    a.append(img, name, date);
    li.append(a);
    return li;
  }));
  $('past').parentElement.hidden = !$('past').children.length;

  hero.day = day;
  hero.sgf = await (await fetch(`days/${day.day}.sgf`)).text();
  hero.draw();
  return day;
}

addEventListener('hashchange', () => {
  if (/^#(\d{4}-\d\d-\d\d)?$/.test(location.hash || '#')) {
    route();
    scrollTo({ top: 0, behavior: calm.matches ? 'auto' : 'smooth' });
  }
});

// ---- Trying out styles -----------------------------------------------------

// The controls speak the page's language, not the config file's. A setting
// that has no name here still gets a control, under its own name.
const groups = {
  Light: { shadow: 'Shadows', night_color: 'New colour at night', daylight: 'Strength', light: 'Light comes' },
  Board: {
    size: 'Size', x: 'Left or right', y: 'Up or down', tilt: 'Camera angle', height: 'Hill height', contours: 'Contour lines',
    mark: 'Mark the last move', stones: 'Show the stones',
  },
  Colours: { color: 'Board', wood: 'Wood', floor: 'Floor', paper: 'Paper', ink: 'Ink', seal: 'Seal', land: "White's land", sea: "Black's sea" },
  Finish: { grain: 'Film grain', vignette: 'Dark corners' },
  More: {},
};
const choices = { plain: 'straight in', window: 'through a window', leaves: 'through leaves' };
const units = { tilt: (v) => `${Math.round(v)}°`, contours: (v) => String(Math.round(v)) };
const percent = (v) => `${Math.round(v * 100)}%`;

// What following the sun does in each style. Classic stays as it always was
// unless asked, and these are the settings that ask it.
const sun = {
  classic: { does: 'Soft shadows go round the stones once a day, and the board drifts through dusk to another colour for the night.', ask: { shadow: 0.6, night_color: '#26324a' } },
  kaya: { does: 'Light crosses the board as the sun crosses your sky, and a lamp comes on after dark.' },
  ink: { does: 'The paper dims and warms with the light outside.' },
  relief: { does: 'The hills are lit from where the sun is, and dim after dark.' },
};
// Settings that do nothing under a steady light.
const sunOnly = ['shadow', 'night_color', 'daylight'];

function element(tag, props, ...children) {
  const e = Object.assign(document.createElement(tag), props);
  e.append(...children);
  return e;
}

const studio = {
  style: 'kaya', looks: {}, sgf: '', minutes: 960, move: 0, total: 0,
  view: new View($('preview'), { limit: 1.4e6 }),

  get look() {
    const ask = sun[this.style]?.ask;
    return this.looks[this.style] ||= { follow: !ask, set: { ...ask } };
  },

  // theme says only what differs from what the program does by itself.
  theme() {
    const { follow, set } = this.look;
    const mine = {};
    for (const { Key, Default } of this.params) {
      if (Key in set && set[Key] !== Default && (follow || !sunOnly.includes(Key))) mine[Key] = set[Key];
    }
    const theme = { style: this.style, styles: { [this.style]: mine } };
    if (!follow && !sun[this.style]?.ask) theme.light = 'off';
    return theme;
  },

  draw() {
    const theme = this.theme();
    if (this.sgf) this.view.show({ SGF: this.sgf, Themes: [theme], Move: this.move, ...moment(this.minutes) });

    const lines = [`style = "${theme.style}"`];
    if (theme.light) lines.push(`light = "${theme.light}"`);
    const mine = Object.entries(theme.styles[theme.style]);
    if (mine.length) lines.push('', `[styles.${theme.style}]`, ...mine.map(([k, v]) => `${k} = ${JSON.stringify(v)}`));
    $('toml').textContent = lines.join('\n');
  },

  choose(name) {
    this.style = name;
    const { Summary, Params } = this.styles.find((s) => s.Name === name);
    this.params = Params;
    $('summary').textContent = Summary;

    const rows = { Light: this.sunlight(), Board: [this.slider('Moves played', { max: this.total, step: 1 }, this.move, String, (v) => { this.move = v; })] };
    for (const p of Params) {
      const group = Object.keys(groups).find((g) => p.Key in groups[g]) || 'More';
      const row = this.control(p, groups[group][p.Key] || p.Key.replaceAll('_', ' '));
      row.title = p.Help;
      if (sunOnly.includes(p.Key)) row.classList.add('sun-only');
      (rows[group] ||= []).push(row);
    }
    $('params').replaceChildren(...Object.keys(groups).filter((g) => rows[g]).map((g) => element('fieldset', {}, element('legend', { textContent: g }), ...rows[g])));
    this.follow(this.look.follow);
  },

  follow(on) {
    this.look.follow = on;
    for (const row of document.querySelectorAll('#params .sun-only')) row.hidden = !on;
    this.draw();
  },

  sunlight() {
    const hint = element('p', { id: 'sun-does', className: 'hint', textContent: sun[this.style]?.does || '' });
    const box = this.tick('Follow the sun', this.look.follow, (on) => this.follow(on));
    box.querySelector('input').setAttribute('aria-describedby', hint.id);
    const time = this.slider('Time of day', { max: 1439, step: 5 }, this.minutes, hhmm, (v) => { this.minutes = v; });
    time.classList.add('sun-only', 'long');
    return [box, hint, time];
  },

  slider(label, range, value, words, set) {
    const out = element('output', { textContent: words(value) });
    const input = element('input', { type: 'range', min: 0, ...range });
    input.value = value;
    input.oninput = () => {
      out.textContent = words(input.valueAsNumber);
      set(input.valueAsNumber);
      this.draw();
    };
    return element('label', { className: 'row' }, element('span', { textContent: label }), input, out);
  },

  tick(label, on, set) {
    const input = element('input', { type: 'checkbox', checked: on });
    input.oninput = () => set(input.checked);
    return element('label', { className: 'tick' }, input, element('span', { textContent: label }));
  },

  control(p, label) {
    const { set } = this.look;
    const value = set[p.Key] ?? p.Default;
    const change = (v) => { set[p.Key] = v; this.draw(); };
    if (p.Kind === 'number') {
      // Nobody wants a board four times the screen while exploring.
      const max = p.Key === 'size' ? 2.5 : p.Max;
      return this.slider(label, { min: p.Min, max, step: max - p.Min > 10 ? 1 : 0.01 }, value, units[p.Key] || percent, (v) => { set[p.Key] = v; });
    }
    if (p.Kind === 'toggle') return this.tick(label, value, change);
    if (p.Kind === 'choice') {
      const input = element('select', {}, ...p.Choices.map((c) => new Option(choices[c] || c, c, false, c === value)));
      input.oninput = () => change(input.value);
      return element('label', { className: 'row' }, element('span', { textContent: label }), input);
    }
    const swatch = element('input', { type: 'color', value: value || '#26324a' });
    if (p.Default) {
      swatch.oninput = () => change(swatch.value);
      return element('label', { className: 'row' }, element('span', { textContent: label }), swatch);
    }
    // A colour that is optional has a box to tick as well. Picking one ticks it.
    const box = this.tick(label, Boolean(value), (on) => change(on ? swatch.value : ''));
    swatch.ariaLabel = label;
    swatch.oninput = () => {
      box.querySelector('input').checked = true;
      change(swatch.value);
    };
    return element('div', { className: 'optional' }, box, swatch);
  },

  start(styles) {
    this.styles = styles.filter((s) => s.Name !== document.documentElement.dataset.unfinished);
    for (const s of this.styles) {
      const radio = element('input', { type: 'radio', name: 'style', value: s.Name, checked: s.Name === this.style });
      radio.onchange = () => this.choose(s.Name);
      $('pick').append(element('label', {}, radio, s.Name));
    }
    $('reset').onclick = () => {
      delete this.looks[this.style];
      this.choose(this.style);
    };
    this.play(hero.day);
  },

  play(day) {
    this.total = day.moves;
    // Two thirds of the way in there is plenty to look at.
    this.move = Math.round(day.moves * 2 / 3);
    this.choose(this.style);
  },
};

// ---- Small things ----------------------------------------------------------

for (const button of document.querySelectorAll('.copy')) {
  button.addEventListener('click', async () => {
    await navigator.clipboard.writeText($(button.dataset.copy).textContent);
    button.textContent = 'Copied';
    setTimeout(() => { button.textContent = 'Copy'; }, 1500);
  });
}

const tabs = [...document.querySelectorAll('[role=tab]')];
function openTab(tab, focus) {
  for (const t of tabs) {
    const on = t === tab;
    t.setAttribute('aria-selected', on);
    t.tabIndex = on ? 0 : -1;
    $(t.getAttribute('aria-controls')).hidden = !on;
  }
  if (focus) tab.focus();
}
tabs.forEach((tab, i) => {
  tab.addEventListener('click', () => openTab(tab));
  tab.addEventListener('keydown', (e) => {
    const step = { ArrowRight: 1, ArrowLeft: -1 }[e.key];
    if (step) openTab(tabs[(i + step + tabs.length) % tabs.length], true);
  });
});
const platform = navigator.userAgentData?.platform || navigator.platform || '';
openTab($(/mac|iphone|ipad/i.test(platform) ? 'tab-macos' : /win/i.test(platform) ? 'tab-windows' : 'tab-linux'));

const styles = pool.start();
await route();
studio.start(await styles);
// The preview is further down and can wait for the board at the top.
new IntersectionObserver((seen, observer) => {
  if (!seen.some((s) => s.isIntersecting)) return;
  observer.disconnect();
  studio.sgf = hero.sgf;
  studio.play(hero.day);
}, { rootMargin: '400px' }).observe($('preview'));
