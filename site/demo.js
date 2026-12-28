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
const target = $("target"), other = $("other"), menu = $("menu"), tasks = [...$("tasks").children];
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
let pointing = false, live = false, idle = 0, zoom = 1, text = "", task = 0;
const held = new Map(); // key code -> seconds held
const down = code => held.has(code);

let shown = "";
function show() {
  // Redraw only what changed: this runs on every frame.
  const now = [pointing, live, task, text].join("\n");
  if (now === shown) return;
  shown = now;
  screen.classList.toggle("pointing", pointing);
  $("mode").classList.toggle("on", pointing);
  $("mode-name").textContent = pointing ? "Pointer mode" : "Keyboard mode";
  note.textContent = text;
  tasks.forEach((li, i) => {
    li.classList.toggle("done", live && i < task);
    li.classList.toggle("now", live && i === task);
  });
}
function finish(step) {
  if (!live || step !== task) return;
  task++;
  if (task === tasks.length) $("say").textContent = "That is all there is to it. Keep playing, or press Esc and install Quill below.";
}
function setMode(on) {
  pointing = on;
  idle = 0;
  held.clear();
  pointer.classList.remove("down");
  for (const k of Object.values(caps)) k.classList.remove("on");
  show();
}

function over(el) {
  const s = screen.getBoundingClientRect(), r = el.getBoundingClientRect();
  const x = s.left + pos.x * s.width, y = s.top + pos.y * s.height;
  return x >= r.left && x <= r.right && y >= r.top && y <= r.bottom;
}

function press(code, char) {
  idle = 0;
  if (code === "CapsLock") {
    setMode(!pointing);
    if (pointing) finish(0);
    caps.CapsLock.classList.add("on");
    return;
  }
  caps[code]?.classList.add("on");
  if (!pointing) {
    if (code === "Backspace") text = text.slice(0, -1);
    else if (code === "Enter") text += "\n";
    else if (char) { text = (text + char).slice(-220); if (char.trim()) finish(4); }
    show();
    return;
  }
  held.set(code, 0);
  if (code === "KeyN" || code === "KeyE") {
    pointer.classList.add("down");
    menu.hidden = true;
    if (over(target)) { target.classList.add("done"); target.textContent = "Saved"; finish(2); }
    if (over(other)) { target.classList.remove("done"); target.textContent = "Save"; }
  }
  if (code === "KeyM" || code === "KeyR") {
    pointer.classList.add("down");
    menu.hidden = false;
    menu.style.left = Math.min(pos.x * 100, 84) + "%";
    menu.style.top = Math.min(pos.y * 100, 76) + "%";
  }
}
function release(code) {
  idle = 0;
  held.delete(code);
  caps[code]?.classList.remove("on");
  if (!["KeyN", "KeyE", "KeyM", "KeyR"].some(down)) pointer.classList.remove("down");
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
let last = performance.now(), wasHovered, offset = 0;
function frame(now) {
  const dt = Math.min((now - last) / 1000, 0.05);
  last = now;
  if (pointing) {
    idle = held.size ? 0 : idle + dt;
    if (idle > IDLE) {
      setMode(false);
      if (live) $("say").textContent = "10 seconds without a key, so Quill went back to typing.";
    }
    const scroll = down("KeyS"), zooming = down("KeyZ");
    if (scroll) {
      const dy = (down("KeyJ") - down("KeyK")) * 260 * dt;
      if (dy) { offset = Math.max(0, Math.min(scroller.scrollHeight - scroller.clientHeight, offset + dy)); scroller.scrollTop = offset; if (dy > 0) finish(3); }
    } else if (zooming) {
      zoom = Math.max(0.8, Math.min(1.8, zoom * (1 + (down("KeyJ") - down("KeyK")) * dt)));
      scroller.style.fontSize = zoom + "em";
    } else {
      const w = 1920, h = w * screen.clientHeight / screen.clientWidth;
      pos.x = Math.max(0, Math.min(0.995, pos.x + axis("KeyH", "KeyL", pos.x * w, w, dt) / w));
      pos.y = Math.max(0, Math.min(0.985, pos.y + axis("KeyK", "KeyJ", pos.y * h, h, dt) / h));
    }
    for (const [code, t] of held) held.set(code, t + dt);
    if (over(target)) finish(1);
  }
  const hovered = pointing ? [target, other].find(over) : undefined;
  if (hovered !== wasHovered) {
    wasHovered?.classList.remove("over");
    hovered?.classList.add("over");
    wasHovered = hovered;
  }
  // The tip of the arrow is at 4,2 in its 24-unit drawing.
  const size = pointer.clientWidth / 24;
  pointer.style.transform = `translate(${pos.x * screen.clientWidth - 4 * size}px, ${pos.y * screen.clientHeight - 2 * size}px)`;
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
  zoom = 1; offset = 0; task = 0; text = "";
  scroller.scrollTop = 0; scroller.style.fontSize = "";
  menu.hidden = true;
  target.classList.remove("done"); target.textContent = "Save";
  setMode(false);
}
function takeOver() {
  if (live) return;
  live = true;
  reset();
  screen.classList.add("live");
  $("say").textContent = "Your keyboard controls this screen now. Press Esc to leave.";
  const laptop = screen.parentElement, box = laptop.getBoundingClientRect();
  if (box.top < 0 || box.bottom > innerHeight) laptop.scrollIntoView({ behavior: calm ? "auto" : "smooth" });
}
function leave() {
  if (!live) return;
  live = false;
  screen.classList.remove("live");
  $("say").textContent = "Turn CapsLock off if your keyboard still has it on.";
  setMode(false);
}
// On click, not on press: the button hides, and hiding it halfway through a
// click would lose the keyboard focus. Clicks on the button arrive here too.
screen.addEventListener("click", () => { screen.focus({ preventScroll: true }); takeOver(); });
screen.addEventListener("blur", () => { if (live) setMode(pointing); });

const MAC = /Mac/.test(navigator.platform);
screen.addEventListener("keydown", e => {
  if (e.target !== screen || e.ctrlKey || e.altKey || e.metaKey) return;
  if (!live) { if (e.code === "Enter") { e.preventDefault(); takeOver(); } return; }
  if (e.code === "Tab") return;
  if (e.code === "Escape") { leave(); screen.blur(); return; }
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
const wait = ms => new Promise((ok, stop) => setTimeout(() => (live ? stop(new Error("taken over")) : ok()), ms));
async function tap(code, char) { press(code, char); await wait(110); release(code); await wait(60); }
async function goTo(el) {
  for (let i = 0; i < 400 && !over(el); i++) {
    const s = screen.getBoundingClientRect(), r = el.getBoundingClientRect();
    const dx = r.left + r.width / 2 - s.left - pos.x * s.width, dy = r.top + r.height / 2 - s.top - pos.y * s.height;
    for (const [code, want] of [["KeyL", dx > r.width / 3], ["KeyH", dx < -r.width / 3], ["KeyJ", dy > r.height / 3], ["KeyK", dy < -r.height / 3]]) {
      if (want && !down(code)) press(code);
      if (!want && down(code)) release(code);
    }
    await wait(16);
  }
  for (const code of ["KeyH", "KeyJ", "KeyK", "KeyL"]) release(code);
}
async function play() {
  try {
    for (;;) {
      reset();
      for (const c of "dear anna, ") await tap(c === " " ? "Space" : c === "," ? "Comma" : "Key" + c.toUpperCase(), c);
      await wait(400);
      await tap("CapsLock"); await wait(500);
      await goTo(target); await wait(250);
      await tap("KeyN"); await wait(700);
      press("KeyS"); await wait(200); press("KeyJ"); await wait(1100); release("KeyJ"); release("KeyS"); await wait(500);
      await tap("CapsLock"); await wait(300);
      for (const c of "all saved") await tap(c === " " ? "Space" : "Key" + c.toUpperCase(), c);
      await wait(2500);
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
