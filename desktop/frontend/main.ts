// The main window: downloads, + (film or list), global pause, films not
// downloaded, status bar. It shows the view the Go service Todown builds
// (every label, badge and line comes from Go) and calls it; it never reads
// the clipboard.
import { Events } from "@wailsio/runtime";
import { Todown, type MainView, type Preview, type Row } from "./bindings/github.com/abroudoux/todown/desktop";
import { MenuAdd, MenuDeleteSelection } from "./bindings/events";
import { Selection, toggleKey } from "./selection";

const $ = <T extends HTMLElement = HTMLElement>(id: string) => document.getElementById(id) as T;

function message(err: unknown): string {
  if (err && typeof err === "object" && "message" in err) {
    return String((err as { message: unknown }).message);
  }
  return String(err);
}

function el<K extends keyof HTMLElementTagNameMap>(tag: K, cls = "", text = ""): HTMLElementTagNameMap[K] {
  const e = document.createElement(tag);
  if (cls) e.className = cls;
  if (text) e.textContent = text;
  return e;
}

function setText(id: string, text: string) {
  const e = $(id);
  e.textContent = text;
  e.hidden = text === "";
}

let view: MainView | null = null;
let started = false;

// --- Errors ---

function alertError(err: unknown) {
  const text = message(err);
  if (!text) return;
  $("alert-message").textContent = text;
  const d = $<HTMLDialogElement>("alert");
  if (!d.open) d.showModal();
}

// act runs a call, shows its error, then refreshes.
async function act(run: () => Promise<unknown>) {
  try {
    await run();
  } catch (err) {
    alertError(err);
  }
  await refresh();
}

// --- Downloads list ---

const SYMBOLS: Record<string, string> = {
  downloading: "↓",
  paused: "❚❚",
  finished: "✓",
  waiting: "◷",
  processing: "…",
  done: "✓",
  error: "!",
};

const selection = new Selection(() => paintSelection());

function rowById(hash: string): Row | undefined {
  return (view?.rows ?? []).find((r) => r.hash === hash);
}

function renderRows() {
  const rows = view?.rows ?? [];
  const list = $("downloads");
  selection.setIds(rows.map((r) => r.hash));
  $("downloads-loading").hidden = true;
  $("downloads-empty").hidden = rows.length > 0;
  list.hidden = rows.length === 0;
  $("empty-title").textContent = view?.empty_title ?? "";
  $("empty-text").textContent = view?.empty_text ?? "";

  list.replaceChildren(
    ...rows.map((r) => {
      const li = el("div", "row");
      li.dataset.hash = r.hash;
      li.setAttribute("role", "option");

      const icon = el("span", "icon " + r.icon, SYMBOLS[r.icon] ?? "↓");
      icon.setAttribute("aria-hidden", "true");

      const body = el("div", "row-body");
      const head = el("div", "row-head");
      head.append(el("span", "row-name", r.name), el("span", "badge", r.badge));
      body.append(head);
      if (r.show_bar) {
        const bar = el("div", "bar" + (r.paused ? " dim" : ""));
        const fill = el("div", "fill");
        fill.style.width = Math.round(r.progress * 1000) / 10 + "%";
        bar.append(fill);
        body.append(bar);
      }
      body.append(el("div", "row-line", r.line));

      const buttons = el("div", "row-buttons");
      if (r.can_toggle) {
        const b = el("button", "tool small", r.paused ? "▶" : "❚❚");
        b.type = "button";
        b.title = r.toggle_label;
        b.setAttribute("aria-label", r.toggle_label);
        b.addEventListener("click", (e) => {
          e.stopPropagation();
          act(() => Todown.Pause(r.hash, !r.paused));
        });
        buttons.append(b);
      }
      if (r.can_play) {
        const b = el("button", "tool small", "▶︎▭");
        b.type = "button";
        b.title = "Lire le film";
        b.setAttribute("aria-label", "Lire le film");
        b.addEventListener("click", (e) => {
          e.stopPropagation();
          act(() => Todown.Play(r.hash));
        });
        buttons.append(b);
      }
      li.append(icon, body, buttons);
      return li;
    }),
  );
  paintSelection();
}

function paintSelection() {
  $("downloads")
    .querySelectorAll<HTMLElement>(".row")
    .forEach((li) => {
      const on = selection.has(li.dataset.hash ?? "");
      li.classList.toggle("selected", on);
      li.setAttribute("aria-selected", String(on));
    });
}

function rowOf(e: Event): HTMLElement | null {
  return (e.target as HTMLElement).closest<HTMLElement>(".row");
}

$("downloads").addEventListener("mousedown", (e) => {
  if (e.button !== 0) return;
  const li = rowOf(e);
  if ((e.target as HTMLElement).closest("button")) return;
  if (!li) {
    selection.clear();
    return;
  }
  // e.detail > 1: the second click of a double-click keeps the selection.
  if (e.detail <= 1) selection.click(li.dataset.hash!, e);
});

// Double-click plays a finished film (shows it otherwise), without
// touching the selection; with ⌘ or Shift it only selects.
$("downloads").addEventListener("dblclick", (e) => {
  const li = rowOf(e);
  if (!li || e.shiftKey || toggleKey(e) || (e.target as HTMLElement).closest("button")) return;
  act(() => Todown.Play(li.dataset.hash!));
});

$("downloads").addEventListener("keydown", (e) => {
  if (selection.key(e)) {
    e.preventDefault();
    const cur = selection.current;
    if (cur) $("downloads").querySelector(`[data-hash="${CSS.escape(cur)}"]`)?.scrollIntoView({ block: "nearest" });
    return;
  }
  if ((e.key === "Backspace" || e.key === "Delete") && !e.metaKey && !e.ctrlKey) {
    e.preventDefault();
    requestDelete();
  }
});

// --- Removal (one confirmation for the whole selection) ---

async function requestDelete() {
  const hashes = selection.list();
  if (hashes.length === 0 || anyDialogOpen()) return;
  const c = await Todown.ConfirmDelete(hashes.length);
  $("confirm-title").textContent = c.title;
  $("confirm-message").textContent = c.message;
  $("confirm-ok").textContent = c.button;
  const d = $<HTMLDialogElement>("confirm");
  d.returnValue = "";
  d.showModal();
  $("confirm-ok").focus(); // Entrée retire, Échap annule
  d.addEventListener(
    "close",
    () => {
      if (d.returnValue === "ok") act(() => Todown.Delete(hashes));
      $("downloads").focus();
    },
    { once: true },
  );
}

function anyDialogOpen() {
  return document.querySelector("dialog[open]") !== null;
}

// --- Context menu of a row ---

function closeMenu() {
  $("row-menu").hidden = true;
}

$("downloads").addEventListener("contextmenu", (e) => {
  e.preventDefault();
  const li = rowOf(e);
  if (!li) return;
  const hash = li.dataset.hash!;
  selection.contextClick(hash);
  const r = rowById(hash);
  if (!r || !view) return;
  const items: (null | [string, () => void])[] = [];
  if (r.can_play) items.push(["Lire", () => act(() => Todown.Play(hash))]);
  items.push([view.reveal_label, () => act(() => Todown.Reveal(hash))]);
  if (r.can_toggle) items.push([r.toggle_label, () => act(() => Todown.Pause(hash, !r.paused))]);
  items.push(null);
  items.push([selection.size > 1 ? "Retirer la sélection…" : "Retirer…", () => requestDelete()]);

  const menu = $("row-menu");
  menu.replaceChildren(
    ...items.map((it) => {
      const li = el("li", it ? "item" : "separator", it ? it[0] : "");
      li.setAttribute("role", it ? "menuitem" : "separator");
      if (it) {
        li.addEventListener("click", () => {
          closeMenu();
          it[1]();
        });
      }
      return li;
    }),
  );
  menu.hidden = false;
  const w = menu.offsetWidth;
  const h = menu.offsetHeight;
  menu.style.left = Math.min(e.clientX, window.innerWidth - w - 4) + "px";
  menu.style.top = Math.min(e.clientY, window.innerHeight - h - 4) + "px";
});
document.addEventListener("mousedown", (e) => {
  if (!(e.target as HTMLElement).closest("#row-menu")) closeMenu();
});
window.addEventListener("blur", closeMenu);
document.addEventListener("keydown", (e) => {
  if (e.key === "Escape") closeMenu();
});
// No browser menu elsewhere (text fields keep theirs: copy, paste).
document.addEventListener("contextmenu", (e) => {
  if (!(e.target as HTMLElement).closest("input, textarea")) e.preventDefault();
});

// --- Toolbar and status bar ---

function renderChrome() {
  if (!view) return;
  const v = view;
  const add = $<HTMLButtonElement>("add");
  add.title = v.add_help;

  const all = $<HTMLButtonElement>("all");
  all.textContent = v.all_action === "resume" ? "↻" : "⏸";
  all.title = v.all_help;
  all.setAttribute("aria-label", v.all_label);
  all.disabled = !v.all_enabled;

  const missing = $<HTMLButtonElement>("missing");
  missing.hidden = v.missing_count === 0;
  missing.title = v.missing_help;

  $("rate-down").textContent = "↓ " + v.down;
  $("rate-up").textContent = "↑ " + v.up;
  $("status-message").textContent = v.message;
  const dot = $("engine-dot");
  dot.classList.toggle("on", v.engine_ok);
  dot.title = v.engine_help;
  $("link-hint").textContent = v.add_hint;

  renderMissing();
}

$("all").addEventListener("click", () => {
  if (!view) return;
  act(() => (view!.all_action === "resume" ? Todown.ResumeAll() : Todown.PauseAll()));
});
$("open-films").addEventListener("click", () => act(() => Todown.OpenFilmsDir()));
$("open-settings").addEventListener("click", () => Todown.ShowSettings());

// --- Polling ---

let timer: number | undefined;

async function refresh() {
  try {
    view = await Todown.Status();
    renderRows();
    renderChrome();
  } catch (err) {
    $("status-message").textContent = message(err);
    $("engine-dot").classList.remove("on");
  }
}

// Fast while the window is in front, slowly otherwise.
function schedule() {
  window.clearTimeout(timer);
  timer = window.setTimeout(
    async () => {
      await refresh();
      schedule();
    },
    document.hasFocus() ? 2000 : 15000,
  );
}
window.addEventListener("focus", () => {
  refresh();
  schedule();
});

// --- Add: link, then film or list ---

let preview: Preview | null = null;
let listParent = ""; // place chosen for the list; "" = the host's default
let busy = false;

function step(name: "link" | "film" | "list") {
  $("link-step").hidden = name !== "link";
  $("film-step").hidden = name !== "film";
  $("list-step").hidden = name !== "list";
}

function openAdd(link = "") {
  closeMenu();
  preview = null;
  listParent = "";
  $<HTMLInputElement>("link").value = link;
  setText("link-error", "");
  $("link-hint").hidden = false;
  step("link");
  const d = $<HTMLDialogElement>("add-sheet");
  if (!d.open) d.showModal();
  $("link").focus();
  if (link) search();
}

function closeAdd() {
  $<HTMLDialogElement>("add-sheet").close();
}

function setBusy(button: string, on: boolean, label: string) {
  busy = on;
  const b = $<HTMLButtonElement>(button);
  if (on) {
    b.dataset.label = b.textContent ?? "";
    b.textContent = label;
  } else if (b.dataset.label) {
    b.textContent = b.dataset.label;
  }
  b.disabled = on;
}

async function search() {
  const link = $<HTMLInputElement>("link").value;
  if (busy || link.trim() === "") return;
  setText("link-error", "");
  $("link-hint").hidden = false;
  setBusy("link-search", true, "Recherche…");
  $<HTMLInputElement>("link").disabled = true;
  try {
    preview = await Todown.Resolve(link);
    if (preview.film) showFilm();
    else if (preview.list) showList();
  } catch (err) {
    $("link-hint").hidden = true;
    setText("link-error", "⚠ " + message(err));
  } finally {
    setBusy("link-search", false, "");
    $<HTMLInputElement>("link").disabled = false;
  }
}

let version = "";

function showFilm() {
  const f = preview!.film!;
  const cover = $<HTMLImageElement>("film-cover");
  cover.hidden = f.cover === "";
  if (f.cover) cover.src = f.cover;
  $("film-title").textContent = f.title;
  $("film-year").textContent = f.year;
  $("film-hint").textContent = f.hint;
  setText("film-error", "");
  version = f.selected;
  const body = $("versions").querySelector("tbody")!;
  body.replaceChildren(
    ...(f.versions ?? []).map((v) => {
      const tr = el("tr");
      tr.dataset.hash = v.hash;
      tr.tabIndex = -1;
      const q = el("td", "strong", v.quality);
      tr.append(q, el("td", "", v.source), el("td", "", v.codec), el("td", "num", v.size), el("td", "num", v.seeds));
      tr.addEventListener("click", () => pickVersion(v.hash));
      tr.addEventListener("dblclick", () => {
        pickVersion(v.hash);
        download();
      });
      return tr;
    }),
  );
  pickVersion(version);
  step("film");
  $("film-download").focus();
}

function pickVersion(hash: string) {
  version = hash;
  $("versions")
    .querySelectorAll<HTMLElement>("tbody tr")
    .forEach((tr) => tr.classList.toggle("selected", tr.dataset.hash === hash));
  $<HTMLButtonElement>("film-download").disabled = hash === "";
}

$("versions").addEventListener("keydown", (e) => {
  const rows = [...$("versions").querySelectorAll<HTMLElement>("tbody tr")];
  const i = rows.findIndex((tr) => tr.dataset.hash === version);
  if (e.key === "ArrowDown" || e.key === "ArrowUp") {
    e.preventDefault();
    const j = Math.max(0, Math.min(rows.length - 1, i + (e.key === "ArrowDown" ? 1 : -1)));
    pickVersion(rows[j].dataset.hash!);
  }
});
$("versions").tabIndex = 0;

async function download() {
  if (busy || !preview || version === "") return;
  setText("film-error", "");
  setBusy("film-download", true, "Ajout…");
  try {
    await Todown.Add(preview.link, version);
    closeAdd();
    await refresh();
  } catch (err) {
    setText("film-error", "⚠ " + message(err));
  } finally {
    setBusy("film-download", false, "");
  }
}

function showList() {
  const l = preview!.list!;
  $("list-name").textContent = l.name;
  $("list-count").textContent = l.count;
  setLocation(l.location);
  $("list-hint").textContent = l.hint;
  setText("list-error", "");
  step("list");
  $("list-import").focus();
}

function setLocation(location: string) {
  $("list-location").textContent = "‎" + location + "‎";
  $("list-location").title = location;
}

$("list-choose").addEventListener("click", async () => {
  const l = preview?.list;
  if (!l) return;
  try {
    const loc = await Todown.ChooseListLocation(listParent || l.parent, l.folder);
    if (loc.parent !== "") {
      listParent = loc.parent;
      setLocation(loc.location);
    }
  } catch (err) {
    setText("list-error", "⚠ " + message(err));
  }
});

async function importList() {
  const l = preview?.list;
  if (busy || !l) return;
  setText("list-error", "");
  setBusy("list-import", true, "Lancement…");
  try {
    await Todown.ImportList(l.url, listParent);
    closeAdd();
    await refresh();
  } catch (err) {
    setText("list-error", "⚠ " + message(err));
  } finally {
    setBusy("list-import", false, "");
  }
}

$("link-step").addEventListener("submit", (e) => {
  e.preventDefault();
  search();
});
$("film-step").addEventListener("submit", (e) => {
  e.preventDefault();
  download();
});
$("list-step").addEventListener("submit", (e) => {
  e.preventDefault();
  importList();
});
$("link").addEventListener("input", () => {
  $<HTMLButtonElement>("link-search").disabled = $<HTMLInputElement>("link").value.trim() === "";
});
document.querySelectorAll("[data-cancel]").forEach((b) => b.addEventListener("click", closeAdd));
$("add-sheet").addEventListener("close", () => {
  preview = null;
  $("downloads").focus();
});
$("add").addEventListener("click", () => openAdd());
// Return is the default button of the sheet (as on macOS), even when
// another button (« Modifier… », « Annuler ») has the focus; Space presses
// the focused button.
$("add-sheet").addEventListener("keydown", (e) => {
  if (e.key !== "Enter" || !(e.target instanceof HTMLButtonElement) || e.target.type === "submit") return;
  e.preventDefault();
  const form = [...$("add-sheet").querySelectorAll<HTMLFormElement>("form.step")].find((f) => !f.hidden);
  form?.requestSubmit();
});

// --- Drag and drop of a link ---

function droppedLink(dt: DataTransfer): string {
  const uris = dt.getData("text/uri-list");
  const first = uris
    .split(/\r?\n/)
    .map((l) => l.trim())
    .find((l) => l !== "" && !l.startsWith("#"));
  return first ?? dt.getData("text/plain").trim();
}

let dragDepth = 0;
function canDrop(e: DragEvent) {
  const types = e.dataTransfer?.types ?? [];
  return types.includes("text/uri-list") || types.includes("text/plain");
}
document.addEventListener("dragenter", (e) => {
  if (!started || !canDrop(e)) return;
  dragDepth++;
  $("drop-hint").hidden = anyDialogOpen();
});
document.addEventListener("dragleave", () => {
  dragDepth = Math.max(0, dragDepth - 1);
  if (dragDepth === 0) $("drop-hint").hidden = true;
});
document.addEventListener("dragover", (e) => {
  if (!started || !canDrop(e)) return;
  e.preventDefault();
  if (e.dataTransfer) e.dataTransfer.dropEffect = "copy";
});
document.addEventListener("drop", (e) => {
  dragDepth = 0;
  $("drop-hint").hidden = true;
  if (!started || !e.dataTransfer) return;
  if ((e.target as HTMLElement).closest("input")) return; // dropped into the field: the field takes it
  e.preventDefault();
  const link = droppedLink(e.dataTransfer);
  if (link === "") return;
  if (!anyDialogOpen() || $<HTMLDialogElement>("add-sheet").open) openAdd(link);
});

// --- Films not downloaded ---

const missingSel = new Selection(() => paintMissing());
let missingIds: string[] = [];

function renderMissing() {
  const m = view?.missing;
  const box = $("missing-list");
  if (!m) return;
  missingIds = (m.groups ?? []).flatMap((g) => (g.films ?? []).map((f) => f.id));
  missingSel.setIds(missingIds);
  box.replaceChildren(
    ...(m.groups ?? []).map((g) => {
      const section = el("section", "missing-group");
      const head = el("div", "missing-head");
      const retry = el("button", "link", "Réessayer la liste");
      retry.type = "button";
      retry.disabled = !m.can_retry || busy;
      retry.addEventListener("click", () => act(() => Todown.RetryList(g.url)));
      head.append(el("span", "", g.list), retry);
      section.append(head);
      for (const f of g.films ?? []) {
        const row = el("div", "missing-row");
        row.dataset.id = f.id;
        row.setAttribute("role", "option");
        row.append(el("div", "", f.name), el("div", "muted small-line", f.reason));
        section.append(row);
      }
      return section;
    }),
  );
  paintMissing();
  const d = $<HTMLDialogElement>("missing-sheet");
  if (d.open && missingIds.length === 0) d.close();
}

function paintMissing() {
  $("missing-list")
    .querySelectorAll<HTMLElement>(".missing-row")
    .forEach((r) => {
      const on = missingSel.has(r.dataset.id ?? "");
      r.classList.toggle("selected", on);
      r.setAttribute("aria-selected", String(on));
    });
}

$("missing-list").addEventListener("mousedown", (e) => {
  if (e.button !== 0) return;
  const r = (e.target as HTMLElement).closest<HTMLElement>(".missing-row");
  if (r) missingSel.click(r.dataset.id!, e);
  else if (!(e.target as HTMLElement).closest("button")) missingSel.clear();
});
$("missing-list").addEventListener("keydown", (e) => {
  if (missingSel.key(e)) {
    e.preventDefault();
    return;
  }
  // ⌫ removes the selected rows from the list (no confirmation, as before).
  if ((e.key === "Backspace" || e.key === "Delete") && missingSel.size > 0) {
    e.preventDefault();
    const ids = missingSel.list();
    missingSel.clear();
    act(() => Todown.RemoveMissing(ids));
  }
});
$("missing").addEventListener("click", () => {
  $<HTMLDialogElement>("missing-sheet").showModal();
  $("missing-list").focus();
});
$("missing-clear").addEventListener("click", () => act(() => Todown.ClearMissing()));
$("missing-ok").addEventListener("click", () => $<HTMLDialogElement>("missing-sheet").close());

// --- Keyboard and menus ---

document.addEventListener("keydown", (e) => {
  if (!started || !view) return;
  const mod = e.metaKey || e.ctrlKey;
  // On macOS the menu bar handles ⌘N and ⌘⌫ (events below).
  if (!view.menu_shortcuts && mod && (e.key === "n" || e.key === "N")) {
    e.preventDefault();
    openAdd();
  } else if (!view.menu_shortcuts && mod && e.key === ",") {
    e.preventDefault();
    Todown.ShowSettings();
  }
});
Events.On(MenuAdd, () => {
  if (started && !anyDialogOpen()) openAdd();
});
Events.On(MenuDeleteSelection, () => {
  if (started) requestDelete();
});

// --- Start ---

// enterMain leaves the onboarding for the main window.
export function enterMain() {
  if (started) return;
  started = true;
  $("app").hidden = true;
  $("home").hidden = false;
  $<HTMLButtonElement>("link-search").disabled = true;
  $("downloads").focus();
  refresh().then(schedule);
}
