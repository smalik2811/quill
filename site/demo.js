"use strict";
// The pointer follows the same rules as Quill itself (internal/quill/curve.go
// and movement.go), scaled from a 1920-wide screen to the size of the demo.
const START = 60, MAX = 2000, TAU = 0.65, PRECISE = 35, NORMAL_SPEED = 1.2;
const IDLE = 10; // seconds until keyboard mode returns
const speedAfter = held => START + (MAX - START) * (1 - Math.exp(-((held / TAU) ** 2)));
const friction = (distance, size, held) =>
  0.4 * Math.max(0, 1 - distance / (size * 0.35)) * Math.min(1, held / 0.4);

const $ = id => document.getElementById(id);
const screen = $("screen"), pointer = $("pointer"), note = $("note"), scroller = $("scroller");
const target = $("target"), other = $("other"), menu = $("menu"), laptop = $("laptop");
const viewer = $("viewer"), file = $("file"), folder = $("folder"), dot = $("dot-target"), full = $("full");
const goButtons = [...document.querySelectorAll("[data-go]")];
const lists = [...document.querySelectorAll("[data-tasks]")], tasksOf = n => [...lists[n - 1].children];
const calm = matchMedia("(prefers-reduced-motion: reduce)").matches;

// --- keyboard picture
const ROLES = {
  KeyQ: ["nav", "back"], KeyW: ["nav", "next"], KeyE: ["click", "click"], KeyR: ["click", "right"],
  KeyA: ["hold", "accurate", "aim"], KeyS: ["hold", "scroll"], KeyZ: ["hold", "zoom"],
  KeyH: ["move", "left"], KeyJ: ["move", "down"], KeyK: ["move", "up"], KeyL: ["move", "right"],
  KeyN: ["click", "click"], KeyM: ["click", "right"], CapsLock: ["caps", "switch"],
};
const caps = {};
for (const [before, letters, after] of [["pad", "QWERTYUIOP", "pad"], ["caps", "ASDFGHJKL", ""], ["pad3", "ZXCVBNM", "pad2"]]) {
  const row = document.createElement("div");
  row.className = "row";
  const add = (code, label) => {
    const key = document.createElement("div"), [role, hint, short] = ROLES[code] || ["", ""];
    key.className = "key " + (code ? role : label);
    if (code) {
      key.append(code === "CapsLock" ? "Caps" : label);
      const small = document.createElement("small");
      small.textContent = hint;
      if (short) small.dataset.short = short; // for when the keys are too narrow
      key.append(small);
      key.dataset.code = code;
      caps[code] = key;
    }
    row.append(key);
  };
  before === "caps" ? add("CapsLock") : add("", before);
  for (const l of letters) add("Key" + l, l);
  if (after) add("", after);
  $("board").append(row);
}

// --- state
let pos = { x: 0.3, y: 0.55 }; // fractions of the screen
let pointing = false, live = false, idle = 0, zoom = 1, text = "";
let ws = 1;                    // the workspace on screen
let done = [];                 // for each workspace, the steps finished
let view = { s: 1, x: 0, y: 0 }; // the picture: its zoom, and its offset in viewer sizes
let drag = null;               // "file" or "picture" while the button is held on it
let moved = { x: 0, y: 0 };    // how far the file has been dragged, in screen sizes
let page = 1;                  // in the browser of workspace 3
const held = new Map(); // key code -> seconds held
const down = code => held.has(code);

let shown = "";
function show() {
  // Redraw only what changed: this runs on every frame.
  const now = [pointing, live, ws, done.map(d => [...d]).join("/"), message, text].join("\n");
  if (now === shown) return;
  shown = now;
  screen.classList.toggle("pointing", pointing);
  $("mode").classList.toggle("on", pointing);
  $("mode-name").textContent = pointing ? "Pointer mode" : "Keyboard mode";
  note.textContent = text;
  const steps = tasksOf(ws), next = steps.findIndex((_, i) => !done[ws].has(i));
  // Once every step is done, what comes next stays up, whatever else happens.
  const finished = live && next < 0;
  if (finished || message) $("say").textContent = finished ? PRAISE[ws] : message;
  $("say").classList.toggle("next", finished);
  $("hint").classList.toggle("next", finished);
  goButtons.forEach((b, i) => b.classList.toggle("next", finished && i === ws));
  steps.forEach((li, i) => {
    li.classList.toggle("done", live && done[ws].has(i));
    li.classList.toggle("now", live && i === next);
  });
  // In full screen the list is out of sight, so the next step is shown there.
  $("hint").replaceChildren(...(live && next >= 0 ? steps[next] : $("say")).cloneNode(true).childNodes);
}
let message = "";
const tell = m => { message = m; };
const ABOUT = ["", "Move, click, scroll and type.", "Zoom works in browsers, pictures and maps.", "Drag, go back, aim and right-click."];
const WENT_BACK = "10 seconds without a key, so Quill went back to typing. CapsLock brings the pointer back.";
const PRAISE = {
  1: "That is the whole idea. Next: press CapsLock, move onto 2 at the top and click it.",
  2: "That is zoom. Next: move onto 3 at the top and click it.",
  3: "That is everything Quill does. Keep playing, or press Esc and install it below.",
};
function finish(where, step) {
  if (!live || where !== ws || done[ws].has(step)) return;
  done[ws].add(step);
}
function setWorkspace(n) {
  drop();
  ws = n;
  menu.hidden = true;
  for (const el of screen.querySelectorAll("[data-ws]")) el.hidden = +el.dataset.ws !== n;
  for (const list of lists) list.hidden = +list.dataset.tasks !== n;
  for (const b of goButtons) b.setAttribute("aria-pressed", +b.dataset.go === n);
  if (pointing) finish(n, 0);
  if (live && done[n].size < tasksOf(n).length) tell(ABOUT[n]);
  show();
}
function setMode(on) {
  drop(); // Quill lets go of everything when the mode changes
  pointing = on;
  idle = 0;
  held.clear();
  pointer.classList.remove("down");
  for (const k of Object.values(caps)) k.classList.remove("on");
  $("go-back").classList.remove("lit");
  $("go-next").classList.remove("lit");
  show();
}

function over(el) {
  const s = screen.getBoundingClientRect(), r = el.getBoundingClientRect();
  const x = s.left + pos.x * s.width, y = s.top + pos.y * s.height;
  return r.width > 0 && x >= r.left && x <= r.right && y >= r.top && y <= r.bottom;
}

function press(code, char) {
  idle = 0;
  if (code === "CapsLock") {
    setMode(!pointing);
    if (pointing) finish(ws, 0);
    if (pointing && message === WENT_BACK) tell(ABOUT[ws]);
    caps.CapsLock.classList.add("on");
    return;
  }
  caps[code]?.classList.add("on");
  if (!pointing) {
    if (ws !== 1) return;
    if (code === "Backspace") text = text.slice(0, -1);
    else if (code === "Enter") text += "\n";
    else if (char) { text = (text + char).slice(-220); if (char.trim() && done[1].has(0)) finish(1, 4); }
    show();
    return;
  }
  held.set(code, 0);
  if (code === "KeyN" || code === "KeyE") {
    pointer.classList.add("down");
    const onMenu = over(menu); // a click on the menu must not reach what is behind it
    menu.hidden = true;
    if (onMenu) return;
    if (over(target)) { target.classList.add("done"); target.textContent = "Saved"; finish(1, 2); }
    if (over(other)) { target.classList.remove("done"); target.textContent = "Save"; }
    if (over(dot)) { dot.classList.add("done"); if (down("KeyA")) finish(3, 3); else if (live) tell("Good aim. Now try it while holding A."); }
    if (over(file) && !file.classList.contains("gone")) pickUp();
    else if (over(viewer)) drag = "picture";
    const go = goButtons.find(over);
    if (go) setWorkspace(+go.dataset.go);
    if (live && over(full)) toggleFull();
  }
  if (ws === 3 && (code === "KeyQ" || code === "KeyW")) {
    turnPage(code === "KeyQ" ? -1 : 1);
    $(code === "KeyQ" ? "go-back" : "go-next").classList.add("lit");
  }
  if (code === "KeyM" || code === "KeyR") {
    pointer.classList.add("down");
    menu.hidden = false;
    finish(3, 4);
    // Opens at the pointer, but never past the edge of the screen.
    const room = (at, size, menuSize) => Math.max(0, Math.min(at * size, size - menuSize - 6)) + "px";
    menu.style.left = room(pos.x, screen.clientWidth, menu.offsetWidth);
    menu.style.top = room(pos.y, screen.clientHeight, menu.offsetHeight);
  }
}
function release(code) {
  idle = 0;
  held.delete(code);
  caps[code]?.classList.remove("on");
  if (!["KeyN", "KeyE", "KeyM", "KeyR"].some(down)) pointer.classList.remove("down");
  if (code === "KeyQ") $("go-back").classList.remove("lit");
  if (code === "KeyW") $("go-next").classList.remove("lit");
  if (drag && !down("KeyN") && !down("KeyE")) drop();
}

// --- workspaces 2 and 3
function pickUp() {
  drag = "file";
  // Once it moves, the letter shrinks towards the pointer, wherever it was grabbed.
  const s = screen.getBoundingClientRect(), r = file.querySelector("svg").getBoundingClientRect();
  file.style.setProperty("--dx", s.left + pos.x * s.width - r.left - r.width / 2 + "px");
  file.style.setProperty("--dy", s.top + pos.y * s.height - r.top - r.height / 2 + "px");
}
// The folder takes the letter from a little way off, and grows to show it.
function nearFolder() {
  const s = screen.getBoundingClientRect(), r = folder.getBoundingClientRect(), reach = r.width * 0.35;
  const x = s.left + pos.x * s.width, y = s.top + pos.y * s.height;
  return x > r.left - reach && x < r.right + reach && y > r.top - reach && y < r.bottom + reach;
}
function drop() {
  if (drag === "file") {
    if (file.classList.contains("dragged") && nearFolder()) {
      // Slides into the folder while the style shrinks it to nothing.
      const s = screen.getBoundingClientRect(), r = folder.querySelector("svg").getBoundingClientRect();
      file.classList.add("gone");
      moved.x += (r.left + r.width / 2 - s.left) / s.width - pos.x;
      moved.y += (r.top + r.height / 2 - s.top) / s.height - pos.y;
      placeFile();
      $("folder-name").textContent = "Sent (1)";
      finish(3, 1);
    } else file.style.transform = "";
    moved = { x: 0, y: 0 };
    file.classList.remove("dragged");
    folder.classList.remove("near");
  }
  drag = null;
}
function placeFile() {
  file.style.transform = `translate(${moved.x * screen.clientWidth}px, ${moved.y * screen.clientHeight}px)`;
}
const PAGES = [
  ["Goose feathers", "The five outer feathers of each wing made the best pens."],
  ["How to cut a quill", "Harden the shaft in hot sand, then slice the tip at a slant and split it."],
  ["Steel nibs", "Metal pens took over in the 1800s, because nobody had to sharpen them."],
];
let turned = new Set();
function showPage() {
  $("web-title").textContent = PAGES[page][0];
  $("web-text").textContent = PAGES[page][1];
}
function turnPage(by) {
  page = Math.max(0, Math.min(PAGES.length - 1, page + by));
  turned.add(by);
  if (turned.size === 2) finish(3, 2);
  showPage();
}
function showPicture() {
  const limit = v => Math.max(1 - view.s, Math.min(0, v)); // never past its edges
  view.x = limit(view.x);
  view.y = limit(view.y);
  $("picture").style.transform = `translate(${view.x * 100}%, ${view.y * 100}%) scale(${view.s})`;
}
function canRead() {
  const p = $("print").getBoundingClientRect(), v = viewer.getBoundingClientRect();
  return view.s >= 8 && p.left >= v.left && p.right <= v.right && p.top >= v.top && p.bottom <= v.bottom;
}
// Zooms around the pointer, as maps and picture viewers do.
function zoomPicture(factor) {
  const s = screen.getBoundingClientRect(), v = viewer.getBoundingClientRect();
  const at = (pos, start, size, from, length) => Math.max(0, Math.min(1, (start + pos * size - from) / length));
  const px = at(pos.x, s.left, s.width, v.left, v.width), py = at(pos.y, s.top, s.height, v.top, v.height);
  const next = Math.max(1, Math.min(12, view.s * factor)), k = next / view.s;
  view = { s: next, x: px - (px - view.x) * k, y: py - (py - view.y) * k };
  showPicture();
  if (next >= 8) finish(2, 2);
  if (canRead()) finish(2, 3); // already in view, so there is nothing to scroll
  if (next < 1.3 && done[2].has(2)) finish(2, 4);
}
// Scrolling down shows what is further down, so the picture itself moves up.
function scrollPicture(right, below, dt) {
  if (!right && !below) return;
  const step = 0.8 * viewer.clientHeight * dt;
  view.x -= right * step / viewer.clientWidth;
  view.y -= below * step / viewer.clientHeight;
  showPicture();
  if (canRead()) finish(2, 3);
}
function dragBy(dx, dy) {
  if (drag === "file") {
    moved.x += dx;
    moved.y += dy;
    file.classList.add("dragged");
    folder.classList.toggle("near", nearFolder());
    placeFile();
  } else if (drag === "picture" && view.s > 1) {
    view.x += dx * screen.clientWidth / viewer.clientWidth;
    view.y += dy * screen.clientHeight / viewer.clientHeight;
    showPicture();
    if (canRead()) finish(2, 3);
  }
}

// --- movement
function axis(minus, plus, at, size, dt) {
  const dir = down(plus) - down(minus);
  if (!dir) return 0;
  const t = held.get(dir > 0 ? plus : minus);
  let speed = PRECISE;
  if (!down("KeyA")) speed = speedAfter(t) * (1 - friction(dir > 0 ? size - at : at, size, t));
  return dir * speed * NORMAL_SPEED * dt;
}
const label = $("label");
let last = performance.now(), wasHovered, offset = 0;
function frame(now) {
  const dt = Math.min((now - last) / 1000, 0.05);
  last = now;
  if (pointing) {
    idle = held.size ? 0 : idle + dt;
    if (idle > IDLE) {
      setMode(false);
      if (live) tell(WENT_BACK);
    }
    const scroll = down("KeyS"), zooming = down("KeyZ");
    if (scroll && ws === 2) {
      scrollPicture(down("KeyL") - down("KeyH"), down("KeyJ") - down("KeyK"), dt);
    } else if (scroll) {
      const dy = (down("KeyJ") - down("KeyK")) * 260 * dt;
      if (dy) { offset = Math.max(0, Math.min(scroller.scrollHeight - scroller.clientHeight, offset + dy)); scroller.scrollTop = offset; if (dy > 0 && ws === 1) finish(1, 3); }
    } else if (zooming) {
      const way = down("KeyJ") - down("KeyK");
      if (ws === 2 && way) zoomPicture(1 + way * 1.6 * dt);
      if (ws === 1) {
        zoom = Math.max(0.8, Math.min(1.8, zoom * (1 + way * dt)));
        scroller.style.fontSize = zoom + "em";
      }
    } else {
      const w = 1920, before = { ...pos }, h = w * screen.clientHeight / screen.clientWidth;
      pos.x = Math.max(0, Math.min(0.995, pos.x + axis("KeyH", "KeyL", pos.x * w, w, dt) / w));
      pos.y = Math.max(0, Math.min(0.985, pos.y + axis("KeyK", "KeyJ", pos.y * h, h, dt) / h));
      if (drag && (pos.x !== before.x || pos.y !== before.y)) dragBy(pos.x - before.x, pos.y - before.y);
    }
    for (const [code, t] of held) held.set(code, t + dt);
    if (over(target)) finish(1, 1);
    if (ws === 2 && over(label)) finish(2, 1);
  }
  const hovered = pointing ? (drag === "file" ? [] : over(menu) ? [...menu.children] : [target, other, file, folder, dot, full, ...goButtons]).find(el => over(el) && !el.classList.contains("gone")) : undefined;
  if (hovered !== wasHovered) {
    wasHovered?.classList.remove("over");
    hovered?.classList.add("over");
    wasHovered = hovered;
  }
  // The tip of the arrow is at 55,17 in its 256-unit drawing.
  const size = pointer.clientWidth / 256;
  pointer.style.transform = `translate(${pos.x * screen.clientWidth - 55 * size}px, ${pos.y * screen.clientHeight - 17 * size}px)`;
  const moving = ["KeyH", "KeyJ", "KeyK", "KeyL"].map(k => held.get(k) || 0);
  dotAt(down("KeyS") || down("KeyZ") ? 0 : Math.min(1, Math.max(...moving)));
  show();
  requestAnimationFrame(frame);
}
// --- curve picture
const cx = t => 44 + 420 * t, cy = v => 220 - 200 * v / MAX;
$("curve").setAttribute("d", "M" + Array.from({ length: 51 }, (_, i) => `${cx(i / 50)} ${cy(speedAfter(i / 50)).toFixed(1)}`).join("L"));
let dotTime = -1;
function dotAt(t) {
  if (t === dotTime) return;
  dotTime = t;
  $("dot").setAttribute("cx", cx(t));
  $("dot").setAttribute("cy", cy(speedAfter(t)));
}

// --- the visitor's keyboard
function reset() {
  pos = { x: 0.3, y: 0.55 };
  zoom = 1; offset = 0; text = "";
  done = [0, 1, 2, 3].map(() => new Set());
  view = { s: 1, x: 0, y: 0 }; page = 1; turned = new Set();
  showPicture(); showPage();
  drag = null; file.classList.remove("gone", "dragged"); file.style.transform = ""; moved = { x: 0, y: 0 };
  $("folder-name").textContent = "Sent"; dot.classList.remove("done");
  scroller.scrollTop = 0; scroller.style.fontSize = "";
  target.classList.remove("done"); target.textContent = "Save";
  setMode(false);
  setWorkspace(1);
}
function takeOver() {
  if (live) return;
  live = true;
  round++;
  reset();
  document.body.classList.add("live");
  tell("Your keyboard controls this screen now. Press Esc to leave.");
  const box = laptop.getBoundingClientRect();
  if (box.top < 0 || box.bottom > innerHeight) laptop.scrollIntoView({ behavior: calm ? "auto" : "smooth" });
}
// A page cannot keep CapsLock from working, so it may still be on afterwards.
const INVITE = $("say").textContent, CAPS_ON = "Your CapsLock is still on. Press it once to turn it off.";
for (const type of ["keydown", "keyup", "mousemove"]) addEventListener(type, e => {
  if (message === CAPS_ON && !e.getModifierState("CapsLock")) tell(INVITE);
});
function leave(capsOn) {
  if (!live) return;
  live = false;
  document.body.classList.remove("live");
  tell(capsOn ? CAPS_ON : INVITE);
  setMode(false);
  if (!calm) play();
}
// On click, not on press: the button hides, and hiding it halfway through a
// click would lose the keyboard focus. Clicks on the button arrive here too.
screen.addEventListener("click", e => {
  screen.focus({ preventScroll: true });
  takeOver();
  const go = e.target.closest("[data-go]");
  if (go) setWorkspace(+go.dataset.go);
  if (e.target.closest("#full")) toggleFull();
});

// --- full screen, with the picture of the keyboard
full.hidden = !document.fullscreenEnabled; // iPhones do not offer it
function toggleFull() {
  const change = document.fullscreenElement ? document.exitFullscreen() : laptop.requestFullscreen();
  change.catch(() => tell("Your browser did not allow full screen."));
}
document.addEventListener("fullscreenchange", () => {
  const on = document.fullscreenElement === laptop;
  $("full-name").textContent = on ? "Exit full screen" : "Full screen";
  if (live) screen.focus({ preventScroll: true });
});
// Coming back to a demo in progress is enough, without another click.
laptop.addEventListener("pointerenter", () => {
  if (live && document.activeElement !== screen) screen.focus({ preventScroll: true });
});
screen.addEventListener("blur", () => { if (live) setMode(pointing); });

const MAC = /Mac/.test(navigator.platform);
screen.addEventListener("keydown", e => {
  if (e.target !== screen || e.ctrlKey || e.altKey || e.metaKey) return;
  if (!live) { if (e.code === "Enter") { e.preventDefault(); takeOver(); } return; }
  if (e.code === "Tab") return;
  if (e.code === "Escape") { leave(e.getModifierState("CapsLock")); screen.blur(); return; }
  if (e.repeat && (pointing || e.code === "CapsLock")) { e.preventDefault(); return; }
  const letter = e.code.startsWith("Key");
  if (letter || ["CapsLock", "Backspace", "Enter", "Space"].includes(e.code) || (!pointing && e.key.length === 1)) {
    e.preventDefault();
    // Show what was typed as if CapsLock had stayed off, as Quill keeps it.
    press(e.code, letter ? (e.shiftKey ? e.key.toUpperCase() : e.key.toLowerCase()) : e.key.length === 1 ? e.key : "");
  }
});
screen.addEventListener("keyup", e => {
  if (!live) return;
  // On a Mac, CapsLock sends only a press when turned on and a release when turned off.
  if (MAC && e.code === "CapsLock" && !caps.CapsLock.classList.contains("on")) press("CapsLock");
  if (MAC && e.code === "CapsLock") setTimeout(() => release("CapsLock"), 150);
  else release(e.code);
});
if (MAC) screen.addEventListener("keydown", e => { if (e.code === "CapsLock") setTimeout(() => release("CapsLock"), 150); });

// --- the picture of the keyboard: hold keys stay down when clicked with a mouse
$("board").addEventListener("pointerdown", e => {
  const code = e.target.closest(".key")?.dataset.code;
  if (!code) return;
  e.preventDefault();
  takeOver();
  screen.focus({ preventScroll: true });
  const sticky = e.pointerType === "mouse" && ROLES[code]?.[0] === "hold" && pointing;
  if (sticky && down(code)) return release(code);
  press(code, code.startsWith("Key") ? code[3].toLowerCase() : "");
  if (sticky) return;
  const up = ev => {
    if (ev.pointerId !== e.pointerId) return;
    release(code);
    removeEventListener("pointerup", up);
    removeEventListener("pointercancel", up);
  };
  addEventListener("pointerup", up);
  addEventListener("pointercancel", up);
});

// --- until someone takes over, the demo plays itself, through the same keys
let round = 0; // goes up when someone takes over, which ends the playing
const wait = (ms, mine = round) => new Promise((ok, stop) => setTimeout(() => (live || mine !== round ? stop(new Error("taken over")) : ok()), ms));
async function tap(code, char) { press(code, char); await wait(110); release(code); await wait(60); }
// Stops once it is over the element, or with "middle" only at its centre.
async function goTo(el, { careful = false, middle = false } = {}) {
  for (let i = 0; i < 500; i++) {
    const s = screen.getBoundingClientRect(), r = el.getBoundingClientRect();
    const dx = r.left + r.width / 2 - s.left - pos.x * s.width, dy = r.top + r.height / 2 - s.top - pos.y * s.height;
    const x = r.width * (middle ? 0.1 : 0.33), y = r.height * (middle ? 0.1 : 0.33);
    if (middle ? Math.abs(dx) <= x && Math.abs(dy) <= y : over(el)) break;
    if (careful && !down("KeyA") && Math.hypot(dx, dy) < s.width * 0.03) press("KeyA");
    for (const [code, want] of [["KeyL", dx > x], ["KeyH", dx < -x], ["KeyJ", dy > y], ["KeyK", dy < -y]]) {
      if (want && !down(code)) press(code);
      if (!want && down(code)) release(code);
    }
    await wait(16);
  }
  for (const code of ["KeyH", "KeyJ", "KeyK", "KeyL"]) release(code);
}
async function chord(hold, key, ms) { press(hold); await wait(200); press(key); await wait(ms); release(key); release(hold); }
async function play() {
  try {
    for (;;) {
      reset();
      for (const c of "dear anna, ") await tap(c === " " ? "Space" : c === "," ? "Comma" : "Key" + c.toUpperCase(), c);
      await wait(400);
      await tap("CapsLock"); await wait(500);
      await goTo(target); await wait(250);
      await tap("KeyN"); await wait(700);
      await chord("KeyS", "KeyJ", 1100); await wait(500);
      await tap("CapsLock"); await wait(300);
      for (const c of "all saved") await tap(c === " " ? "Space" : "Key" + c.toUpperCase(), c);
      await wait(1200);

      await tap("CapsLock"); await wait(300);
      await goTo(goButtons[1]); await tap("KeyN"); await wait(500);
      await goTo(label); await wait(200);
      await chord("KeyZ", "KeyJ", 1800); await wait(300);
      press("KeyS"); await wait(150); press("KeyJ");
      for (let i = 0; i < 120 && !canRead(); i++) await wait(16);
      release("KeyJ"); release("KeyS"); await wait(1800);
      await chord("KeyZ", "KeyK", 2100); await wait(400);

      await goTo(goButtons[2]); await tap("KeyN"); await wait(500);
      await goTo(file.querySelector("svg"), { middle: true }); await wait(150); press("KeyE"); await wait(200);
      await goTo(folder.querySelector("svg"), { middle: true }); await wait(250); release("KeyE"); await wait(600);
      await tap("KeyQ"); await wait(800); await tap("KeyW"); await wait(600);
      await goTo(dot, { careful: true }); await tap("KeyE"); release("KeyA"); await wait(1800);
    }
  } catch { /* taken over */ }
}

$("copy").addEventListener("click", async e => {
  try { await navigator.clipboard.writeText($("cmd").textContent); e.target.textContent = "Copied"; }
  catch { getSelection().selectAllChildren($("cmd")); e.target.textContent = "Press Ctrl+C"; }
  setTimeout(() => { e.target.textContent = "Copy"; }, 2000);
});

reset();
requestAnimationFrame(frame);
if (!calm) play();
