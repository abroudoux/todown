// Icons drawn into the app: the same on macOS, Windows and Linux (emoji
// and system symbols differ from one system to another).

const teeth = Array.from({ length: 8 }, (_, i) => `<rect x="10.3" y="1.5" width="3.4" height="5" rx="1" transform="rotate(${i * 45} 12 12)"/>`).join("");

const ICONS: Record<string, string> = {
  folder:
    '<path d="M2 6.5A2.5 2.5 0 0 1 4.5 4h4.6l2 2.2h8.4A2.5 2.5 0 0 1 22 8.7V9H2z" fill="#3a95e3"/>' +
    '<path d="M2 9.2A1.7 1.7 0 0 1 3.7 7.5h16.6A1.7 1.7 0 0 1 22 9.2v8.3a2.5 2.5 0 0 1-2.5 2.5h-15A2.5 2.5 0 0 1 2 17.5z" fill="#62b6f7"/>',
  gear: `<g fill="#8e8e93">${teeth}<circle cx="12" cy="12" r="7.6"/></g><circle cx="12" cy="12" r="3.2" fill="#f2f2f7"/>`,
  add: '<circle cx="12" cy="12" r="10" fill="#34c759"/><path d="M12 7v10M7 12h10" stroke="#fff" stroke-width="2.4" stroke-linecap="round"/>',
  pause: '<rect x="2" y="2" width="20" height="20" rx="5" fill="#0a84ff"/><rect x="8" y="7" width="2.8" height="10" rx="1" fill="#fff"/><rect x="13.2" y="7" width="2.8" height="10" rx="1" fill="#fff"/>',
  play: '<rect x="2" y="2" width="20" height="20" rx="5" fill="#0a84ff"/><path d="M9.5 7.3v9.4a.6.6 0 0 0 .9.5l7.3-4.7a.6.6 0 0 0 0-1l-7.3-4.7a.6.6 0 0 0-.9.5z" fill="#fff"/>',
  film:
    '<rect x="3" y="9" width="18" height="12" rx="2" fill="#3a3a3c"/>' +
    '<path d="M3.2 5.4 19.6 2.5l.6 3.4L3.8 8.8z" fill="#3a3a3c"/>' +
    '<path d="m6.5 4.8 2.4 2.9M11 4l2.4 2.9M15.5 3.2l2.4 2.9" stroke="#fff" stroke-width="1.4"/>' +
    '<path d="M3 12.5h18" stroke="#fff" stroke-width="1.2"/>',
  warning:
    '<path d="M10.3 3.4a2 2 0 0 1 3.4 0l8 14A2 2 0 0 1 20 20.4H4a2 2 0 0 1-1.7-3z" fill="#ffcc00"/>' +
    '<path d="M12 8.5v5.5" stroke="#1c1c1e" stroke-width="2.2" stroke-linecap="round"/><circle cx="12" cy="17" r="1.3" fill="#1c1c1e"/>',
};

// icon returns the SVG markup of one icon (the constant strings above).
export function icon(name: string): string {
  return `<svg class="ico" viewBox="0 0 24 24" aria-hidden="true">${ICONS[name] ?? ""}</svg>`;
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
