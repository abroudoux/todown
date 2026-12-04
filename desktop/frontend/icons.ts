// Icons drawn into the app: the same on macOS, Windows and Linux (emoji
// and system symbols differ from one system to another).

// gearPath outlines a gear with 8 teeth around (12, 12).
function gearPath(): string {
  const pts: string[] = [];
  const n = 8;
  for (let i = 0; i < n; i++) {
    const a = (i / n) * 2 * Math.PI;
    const step = (2 * Math.PI) / n;
    for (const [da, r] of [[-0.3, 6.6], [-0.17, 9], [0.17, 9], [0.3, 6.6]] as const) {
      const t = a + da * step * 1.6;
      pts.push((12 + r * Math.cos(t)).toFixed(2) + " " + (12 + r * Math.sin(t)).toFixed(2));
    }
  }
  return "M" + pts.join("L") + "Z";
}

// Sober line icons in the text colour (currentColor), like system symbols.
const ICONS: Record<string, string> = {
  add: '<path d="M12 5v14M5 12h14"/>',
  pause: '<path d="M9 6v12M15 6v12" stroke-width="2.6"/>',
  play: '<path d="M8 5.5v13l10.5-6.5z" fill="currentColor" stroke-linejoin="round"/>',
  warning: '<path d="M10.3 4.2a2 2 0 0 1 3.4 0l7.5 13a2 2 0 0 1-1.7 3H4.5a2 2 0 0 1-1.7-3z" stroke-linejoin="round"/><path d="M12 9.5v4"/><circle cx="12" cy="16.8" r=".6" fill="currentColor"/>',
  folder: '<path d="M3 7.5A1.5 1.5 0 0 1 4.5 6h4.2l2 2h8.8A1.5 1.5 0 0 1 21 9.5v8A1.5 1.5 0 0 1 19.5 19h-15A1.5 1.5 0 0 1 3 17.5z" stroke-linejoin="round"/>',
  gear: `<path d="${gearPath()}" stroke-linejoin="round"/><circle cx="12" cy="12" r="3"/>`,
  film: '<rect x="3.5" y="10" width="17" height="10" rx="1.5"/><path d="M3.5 6h17v4h-17zM8.5 6l-2 4M13.5 6l-2 4M18.5 6l-2 4" stroke-linejoin="round"/>',
};

// icon returns the SVG markup of one icon (the constant strings above).
export function icon(name: string): string {
  return `<svg class="ico" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" aria-hidden="true">${ICONS[name] ?? ""}</svg>`;
}

// setIcon puts an icon in an element, replacing what it shows.
export function setIcon(el: Element, name: string): void {
  el.innerHTML = icon(name);
}

// fillIcons draws every [data-icon] element of the page.
export function fillIcons(root: ParentNode = document): void {
  root.querySelectorAll<HTMLElement>("[data-icon]").forEach((el) => {
    el.insertAdjacentHTML("afterbegin", icon(el.dataset.icon!));
  });
}
