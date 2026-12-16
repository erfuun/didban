const menu = document.querySelector(".menu");
menu.hidden = false;
function setOpen(open) {
  menu.setAttribute("aria-expanded", String(open));
}
menu.onclick = () => setOpen(menu.getAttribute("aria-expanded") !== "true");
document.querySelector("nav").onclick = () => setOpen(false);
document.addEventListener("keydown", event => {
  if (event.key === "Escape" && menu.getAttribute("aria-expanded") === "true") {
    setOpen(false);
    menu.focus();
  }
});

const views = document.querySelector(".views");
const panels = document.querySelectorAll(".dashboard");
const icons = {
  Overview: "M3 3h7v7H3z M14 3h7v7h-7z M3 14h7v7H3z M14 14h7v7h-7z",
  Errors: "M12 3 1.8 21h20.4Z M12 10v4m0 3v.1",
  Logs: "M3 5h18M3 12h18M3 19h12",
  Alerts: "M5 10a7 7 0 0 1 14 0q0 5 2 8H3q2-3 2-8M10 21h4",
};
Object.entries(icons).forEach(([label, path], index) => {
  const button = document.createElement("button");
  button.innerHTML = `<svg aria-hidden="true" viewBox="0 0 24 24"><path d="${path}"/></svg>${label}`;
  button.setAttribute("aria-pressed", String(index === 0));
  button.onclick = () => {
    panels.forEach((panel, i) => {
      panel.hidden = i !== index;
      views.children[i].setAttribute("aria-pressed", String(i === index));
    });
  };
  views.append(button);
});
views.hidden = false;

// Illustrative traces, kept independent of the monitoring API.
const traces = [
  ["#ffb652", [14,16,12,18,15,20,16,30,23,38,27,28,18,23,20,14,17,14,20,18,26,24,28,42,31,34,22,26,20,22,17,20,25,19,28,24,28]],
  ["#ae92ff", [12,18,15,18,17,21,26,24,28,26,33,27,28,22,26,21,24,21,26,27,29,26,32,29,32,31,38,33,39,34,36,32,29,34,31,37,35]],
  ["#64b6ff", [12,14,12,16,17,16,19,21,20,22,18,21,24,22,26,28,26,30,28,28,31,30,26,29,24,27,26,29,30,31,29,32,30,33,34,32,36]],
  ["#58ddb0", [22,18,21,15,24,18,27,42,22,26,17,19,15,24,21,27,18,22,16,21,18,31,23,34,22,41,26,23,16,20,15,22,18,24,16,18,21]],
];
document.querySelectorAll(".stats div").forEach((card, i) => {
  const [color, points] = traces[i];
  const line = points.map((value, x) => x * 6 + "," + (56 - value)).join(" ");
  card.insertAdjacentHTML("beforeend", `<svg aria-hidden="true" viewBox="0 0 216 56" preserveAspectRatio="none">
    <linearGradient id="fade${i}" x2="0" y2="1">
      <stop stop-color="${color}" stop-opacity=".32"/><stop offset="1" stop-color="${color}" stop-opacity=".02"/>
    </linearGradient>
    <polygon fill="url(#fade${i})" points="0,56 ${line} 216,56"/>
    <polyline points="${line}" stroke="${color}" vector-effect="non-scaling-stroke"/>
  </svg>`);
});

// Draw a static field of amber contours around the preview.
const canvas = document.querySelector("canvas");
function landscape() {
  const w = canvas.clientWidth, h = canvas.clientHeight;
  const ratio = Math.min(2, window.devicePixelRatio);
  canvas.width = w * ratio;
  canvas.height = h * ratio;
  const ctx = canvas.getContext("2d");
  ctx.scale(ratio, ratio);
  const base = h - 360;
  const amplitude = Math.min(1, w / 1050);
  let seed = 43;
  function random() {
    seed = seed * 16807 % 2147483647;
    return seed / 2147483647;
  }
  for (let j = 0; j < w * .6; j++) {
    const x = random() * w, y = random() * base * 1.4;
    ctx.fillStyle = "rgba(255,191,106," + random() * Math.abs(x / w - .5) + ")";
    ctx.fillRect(x, y, 1.4, 1.4);
  }
  for (let row = 0; row < 82; row++) {
    const t = row / 82;
    ctx.beginPath();
    for (let x = 0; x <= w + 4; x += 4) {
      const u = x / w;
      const edge = Math.pow(Math.abs(2 * u - 1), 1.4);
      const peak = Math.exp(-(((u - .085 + .18*t) / .115) ** 2))
                 + Math.exp(-(((u - .93 - .13*t) / .13) ** 2));
      const y = base + 8 + 340*t*t - amplitude * (156*peak + edge*44
        + (22 + edge*32)*Math.sin(18*u + t*7) + 13*Math.cos(38*u - 5*t));
      ctx.lineTo(x, y);
      if (row % 3 === 0 && x % 8 === 0) {
        ctx.fillStyle = "rgba(255,180,64," + (.65 * (1-t)) + ")";
        ctx.fillRect(x, y, 1.5, 1.5);
      }
    }
    ctx.strokeStyle = "rgba(255,151,37," + ((row % 9 ? .23 : .65) * (1-t)) + ")";
    ctx.lineWidth = .85;
    ctx.stroke();
  }
}
new ResizeObserver(landscape).observe(canvas);
