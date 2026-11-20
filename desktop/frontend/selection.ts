// Multi-selection of a list, like a macOS table: click selects one row,
// Shift + click selects a range from the anchor, ⌘ (Ctrl elsewhere) + click
// adds or removes a row, ↑/↓ move, Shift + ↑/↓ extend, ⌘A selects all.

export interface PointerMods {
  shiftKey: boolean;
  metaKey: boolean;
  ctrlKey: boolean;
}

// toggles: ⌘ on macOS, Ctrl elsewhere (Ctrl + click is a right click on macOS).
const isMac = /Mac/.test(navigator.platform) || /Macintosh/.test(navigator.userAgent);
export const toggleKey = (e: PointerMods) => (isMac ? e.metaKey : e.ctrlKey);
// isContextClick: Ctrl + click opens the context menu on macOS; it must not
// change a multi-selection.
export const isContextClick = (e: PointerMods) => isMac && e.ctrlKey;

export class Selection {
  private ids: string[] = [];
  private selected = new Set<string>();
  private anchor: string | null = null;
  // base: the selection when the anchor was set; a Shift range adds to it
  // (rows picked with ⌘ before stay selected).
  private base = new Set<string>();
  private cursor: string | null = null;

  constructor(private changed: () => void) {}

  // setIds keeps the selection of rows still there, in the new order.
  setIds(ids: string[]) {
    this.ids = ids;
    const present = new Set(ids);
    let lost = false;
    for (const id of [...this.selected]) {
      if (!present.has(id)) {
        this.selected.delete(id);
        lost = true;
      }
    }
    if (this.anchor && !present.has(this.anchor)) this.anchor = null;
    if (this.cursor && !present.has(this.cursor)) this.cursor = null;
    if (lost) this.changed();
  }

  has(id: string) {
    return this.selected.has(id);
  }

  get size() {
    return this.selected.size;
  }

  list(): string[] {
    return this.ids.filter((id) => this.selected.has(id));
  }

  clear() {
    if (this.selected.size === 0) return;
    this.selected.clear();
    this.base.clear();
    this.anchor = this.cursor = null;
    this.changed();
  }

  only(id: string) {
    this.selected.clear();
    this.selected.add(id);
    this.anchor = this.cursor = id;
    this.base = new Set(this.selected);
    this.changed();
  }

  click(id: string, e: PointerMods) {
    if (e.shiftKey && this.anchor) {
      this.range(this.anchor, id);
      this.cursor = id;
    } else if (toggleKey(e)) {
      if (this.selected.has(id)) this.selected.delete(id);
      else this.selected.add(id);
      this.anchor = this.cursor = id;
      this.base = new Set(this.selected);
    } else {
      this.only(id);
      return;
    }
    this.changed();
  }

  // contextClick: a right click on a row outside the selection selects it.
  contextClick(id: string) {
    if (!this.selected.has(id)) this.only(id);
  }

  all() {
    this.ids.forEach((id) => this.selected.add(id));
    this.base = new Set(this.selected);
    this.changed();
  }

  // key handles ↑/↓ (with Shift) and ⌘A; it returns true when it used the key.
  key(e: KeyboardEvent): boolean {
    if ((e.key === "a" || e.key === "A") && (isMac ? e.metaKey : e.ctrlKey)) {
      this.all();
      return true;
    }
    if (e.key !== "ArrowDown" && e.key !== "ArrowUp") return false;
    if (this.ids.length === 0) return true;
    const from = this.cursor ? this.ids.indexOf(this.cursor) : -1;
    let to = e.key === "ArrowDown" ? from + 1 : from - 1;
    if (from < 0) to = e.key === "ArrowDown" ? 0 : this.ids.length - 1;
    to = Math.max(0, Math.min(this.ids.length - 1, to));
    const id = this.ids[to];
    if (e.shiftKey && this.anchor) {
      this.range(this.anchor, id);
      this.cursor = id;
      this.changed();
    } else {
      this.only(id);
    }
    return true;
  }

  get current() {
    return this.cursor;
  }

  private range(a: string, b: string) {
    const i = this.ids.indexOf(a);
    const j = this.ids.indexOf(b);
    this.selected = new Set(this.base);
    for (let k = Math.min(i, j); k <= Math.max(i, j); k++) this.selected.add(this.ids[k]);
  }
}
