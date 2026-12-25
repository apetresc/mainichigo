// Draws tiles with the desktop program's own renderer, compiled to WebAssembly.
let ready;
self.mainichigo_ready = () => ready();

const calls = {
  async start({ module, glue }) {
    importScripts(glue);
    const go = new Go();
    const instance = await WebAssembly.instantiate(module, go.importObject);
    const started = new Promise((done) => { ready = done; });
    go.run(instance);
    await started;
    return JSON.parse(check(mainichigo_styles()));
  },
  plan: ({ old, spec }) => JSON.parse(check(mainichigo_plan(old, spec))),
  draw({ spec, x, y, w, h }) {
    const pixels = new Uint8ClampedArray(w * h * 4);
    check(mainichigo_draw(spec, x, y, w, h, pixels));
    return pixels;
  },
};

function check(v) {
  if (v instanceof Error) throw v;
  return v;
}

self.onmessage = async ({ data }) => {
  try {
    const value = await calls[data.call](data);
    postMessage({ value }, value?.buffer ? [value.buffer] : []);
  } catch (e) {
    postMessage({ error: String(e.message || e) });
  }
};
