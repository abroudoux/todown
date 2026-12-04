// The main window: downloads, + (film or list), global pause, films not
// downloaded, status bar. It shows the view the Go service Todown builds
// (every label, badge and line comes from Go) and calls it; it never reads
// the clipboard.
import { Browser, Events } from "@wailsio/runtime";
import { Todown, Updates, type ListFilm, type MainView, type Preview, type Row, type TorrentPreview, type UpdateOffer as Offer } from "./bindings/github.com/abroudoux/todown/desktop";
import { LinkOpen, MenuAdd, MenuDeleteSelection, UpdateOffer, UpdateProgress } from "./bindings/events";
import { Selection, isContextClick, toggleKey } from "./selection";
import { guardDrops, textIntoField } from "./nodrop";
import { fillIcons, setIcon } from "./icons";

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

let shownRows = "";

function renderRows() {
  const rows = view?.rows ?? [];
  const list = $("downloads");
  selection.setIds(rows.map((r) => r.hash));
  // Unchanged rows are left alone, so a double-click, the hover or a
  // context menu survive the polling.
  const key = JSON.stringify(rows);
  if (key === shownRows) return;
  shownRows = key;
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
        const b = el("button", "tool small", "");
        setIcon(b, r.paused ? "play" : "pause");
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
        const b = el("button", "tool small", "");
        setIcon(b, "film");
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
  if (e.button !== 0 || isContextClick(e)) return; // Ctrl + click on macOS: the context menu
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

// confirming: a confirmation is being prepared or shown (a second ⌫ does
// nothing).
let confirming = false;

async function requestDelete() {
  const hashes = selection.list();
  if (hashes.length === 0 || anyDialogOpen() || confirming) return;
  confirming = true;
  let c;
  try {
    c = await Todown.ConfirmDelete(hashes.length);
  } catch (err) {
    confirming = false;
    alertError(err);
    return;
  }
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
      confirming = false;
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
  const t = view.texts;
  if (r.can_play) items.push([t.play, () => act(() => Todown.Play(hash))]);
  items.push([view.reveal_label, () => act(() => Todown.Reveal(hash))]);
  if (r.can_toggle) items.push([r.toggle_label, () => act(() => Todown.Pause(hash, !r.paused))]);
  items.push(null);
  items.push([selection.size > 1 ? t.remove_selection : t.remove, () => requestDelete()]);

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
  setIcon(all, v.all_action === "resume" ? "play" : "pause");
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

  renderNotices();
  renderMissing();
}

// Notices of the migration (from Go, repeated at each launch): « Fermer »
// hides one until the app is opened again.
const closedNotices = new Set<string>();
function renderNotices() {
  const box = $("notices");
  box.replaceChildren();
  for (const text of view?.notices ?? []) {
    if (closedNotices.has(text)) continue;
    const p = document.createElement("div");
    p.className = "notice banner";
    p.setAttribute("role", "status");
    const span = document.createElement("span");
    span.textContent = text;
    const close = document.createElement("button");
    close.type = "button";
    close.className = "btn";
    close.textContent = view!.notice_close;
    close.addEventListener("click", () => {
      closedNotices.add(text);
      renderNotices();
    });
    p.append(span, close);
    box.append(p);
  }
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

// Fast while the window is in front, slowly otherwise, not at all while
// it is hidden.
function schedule() {
  window.clearTimeout(timer);
  if (document.hidden) return;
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
// Hidden window (closed to the menu bar): no polling; the Go keep-alive
// and the engine check go on without it.
document.addEventListener("visibilitychange", () => {
  if (!started) return;
  if (document.hidden) {
    window.clearTimeout(timer);
  } else {
    refresh();
    schedule();
  }
});

// --- Add: link, then film or list ---

let preview: Preview | null = null;
let listParent = ""; // place chosen for the list; "" = the host's default
let busy = false;

function step(name: "link" | "film" | "list" | "torrent") {
  $("link-step").hidden = name !== "link";
  $("film-step").hidden = name !== "film";
  $("list-step").hidden = name !== "list";
  $("torrent-step").hidden = name !== "torrent";
}

// isTorrentPath: TakeLink gives either a Letterboxd link or the path of a
// .torrent file opened with todown.
function isTorrentPath(link: string) {
  return /\.torrent$/i.test(link) && !/^https?:/i.test(link);
}

// addingMissing is the « Non téléchargés » film the add sheet was opened
// for (« Vérifier et ajouter »), at its link missingLink: its version goes
// to its list folder.
let addingMissing = "";
let missingLink = "";

function openAdd(link = "", missingId = "") {
  closeMenu();
  if (torrentStarting) return;
  addingMissing = missingId;
  missingLink = link;
  dropTorrent();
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
  if (torrentStarting) return; // « Télécharger » is under way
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
  // Another link typed in the sheet: a film like any other.
  if (link.trim() !== missingLink.trim()) addingMissing = "";
  setText("link-error", "");
  $("link-hint").hidden = false;
  setBusy("link-search", true, view?.texts.searching ?? "…");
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
      const src = el("td", "", v.source);
      if (v.check) src.append(" ", el("span", "muted", "à vérifier"));
      tr.append(q, src, el("td", "", v.codec), el("td", "num", v.size), el("td", "num", v.seeds));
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
  // An Internet Archive version: its page, and for one found by its title
  // only, what to check.
  const v = preview?.film?.versions?.find((x) => x.hash === hash);
  $("film-note-text").textContent = v?.note ?? "";
  $("film-note-text").hidden = !v?.note;
  $("film-note-page").hidden = !v?.page;
  $("film-note").hidden = !v?.note && !v?.page;
}

$("film-note-page").addEventListener("click", () => {
  const v = preview?.film?.versions?.find((x) => x.hash === version);
  if (v?.page) Browser.OpenURL(v.page);
});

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
  setBusy("film-download", true, view?.texts.adding ?? "…");
  try {
    if (addingMissing !== "") await Todown.AddMissing(addingMissing, version);
    else await Todown.Add(preview.link, version);
    addingMissing = "";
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
  showListFilms(l.films ?? []);
  step("list");
  $("list-import").focus();
}

// --- The films of the list: untick those not to download ---

function listBoxes() {
  return [...$("list-films").querySelectorAll<HTMLInputElement>("input[type=checkbox]")];
}

function showListFilms(films: ListFilm[]) {
  const rows = films.map((f) => {
    const box = document.createElement("input");
    box.type = "checkbox";
    box.checked = f.selected;
    box.dataset.slug = f.slug;
    const name = document.createElement("span");
    name.textContent = f.name;
    const row = document.createElement("label");
    row.append(box, name);
    return row;
  });
  $("list-films").replaceChildren(...rows);
  $("list-films").scrollTop = 0;
  paintListFilms();
}

// paintListFilms updates « Tous les films », the count and the button.
function paintListFilms() {
  const boxes = listBoxes();
  const picked = boxes.filter((b) => b.checked).length;
  for (const b of boxes) b.parentElement!.classList.toggle("off", !b.checked);
  const all = $<HTMLInputElement>("list-all");
  all.checked = picked === boxes.length;
  all.indeterminate = picked > 0 && picked < boxes.length;
  $("list-picked").textContent = `${picked} sur ${boxes.length}`;
  const button = $<HTMLButtonElement>("list-import");
  if (busy) return;
  button.textContent =
    picked === boxes.length ? "Tout télécharger" : picked === 1 ? "Télécharger 1 film" : `Télécharger ${picked} films`;
  button.disabled = picked === 0;
}

// skippedFilms: the slugs of the films left unticked.
function skippedFilms(): string[] {
  return listBoxes()
    .filter((b) => !b.checked)
    .map((b) => b.dataset.slug!);
}

$("list-films").addEventListener("change", paintListFilms);
$("list-all").addEventListener("change", () => {
  const on = $<HTMLInputElement>("list-all").checked;
  for (const b of listBoxes()) b.checked = on;
  paintListFilms();
});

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
  setBusy("list-import", true, view?.texts.starting ?? "…");
  try {
    await Todown.ImportList(l.url, listParent, skippedFilms());
    closeAdd();
    await refresh();
  } catch (err) {
    setText("list-error", "⚠ " + message(err));
  } finally {
    setBusy("list-import", false, "");
    paintListFilms();
  }
}

// --- A .torrent opened with todown ---

// torrent: the sheet of the opened torrent; null when none. Until
// « Télécharger » succeeds, closing the sheet in any way removes it.
let torrent: TorrentPreview | null = null;
let torrentParent = ""; // folder chosen; "" = the films folder
let torrentStarting = false;
let torrentPoll: number | undefined;
// torrentGen changes whenever the torrent of the sheet is dropped: an
// answer for an older one is ignored.
let torrentGen = 0;

async function openTorrent(path: string) {
  closeMenu();
  if (torrentStarting) return;
  addingMissing = "";
  dropTorrent();
  const gen = torrentGen;
  preview = null;
  torrentParent = "";
  setTorrentLocation("");
  const d = $<HTMLDialogElement>("add-sheet");
  // The sheet opens at once, with the file's name until the host answers.
  showTorrent({
    hash: "", title: path.split(/[\\/]/).pop() ?? path, year: "", cover: "", size: "", videos: [], videos_label: "",
    searching: true, status: "", note: "", recognized: false, parent: "", location: "",
  });
  $<HTMLInputElement>("torrent-link").value = "";
  $<HTMLButtonElement>("torrent-download").disabled = true;
  step("torrent");
  if (!d.open) d.showModal();
  $("torrent-download").focus();
  try {
    const t = await Todown.OpenTorrent(path);
    // The sheet was closed (or another torrent opened) meanwhile.
    if (gen !== torrentGen) {
      if (torrent?.hash !== t.hash) void Todown.CancelTorrent(t.hash).catch(() => {});
      return;
    }
    torrentParent = t.parent;
    showTorrent(t);
    $<HTMLButtonElement>("torrent-download").disabled = false;
    $("torrent-download").focus();
    pollTorrent(t.hash);
  } catch (err) {
    if (gen !== torrentGen) return;
    torrent = null;
    setText("torrent-error", "⚠ " + message(err));
  }
}

function showTorrent(t: TorrentPreview) {
  torrent = t;
  const cover = $<HTMLImageElement>("torrent-cover");
  cover.hidden = t.cover === "";
  if (t.cover && cover.src !== t.cover) cover.src = t.cover;
  $("torrent-title").textContent = t.title;
  setText("torrent-year", t.year);
  setText("torrent-size", t.size);
  setText("torrent-status", t.searching ? t.status : "");
  setText("torrent-note", t.note);
  const videos = t.videos ?? [];
  $("torrent-videos").hidden = t.videos_label === "";
  $("torrent-videos-label").textContent = t.videos_label;
  $("torrent-videos-list").replaceChildren(...(t.videos_label === "" ? [] : videos.map((v) => el("li", "", v))));
  // Nothing recognized: the Letterboxd field comes first.
  $("torrent-link-label").classList.toggle("first", !t.recognized && !t.searching);
  // Only the first answer has the place: it stays the one shown (or chosen).
  if (t.location !== "") setTorrentLocation(t.location);
  setText("torrent-error", "");
}

function setTorrentLocation(location: string) {
  $("torrent-location").textContent = "‎" + location + "‎";
  $("torrent-location").title = location;
}

// pollTorrent asks every second where the analysis stands, until it is
// over or the sheet is closed.
function pollTorrent(hash: string) {
  window.clearTimeout(torrentPoll);
  if (!torrent?.searching) return;
  torrentPoll = window.setTimeout(async () => {
    if (torrent?.hash !== hash) return;
    try {
      const t = await Todown.TorrentPreview(hash);
      if (torrent?.hash !== hash) return;
      showTorrent(t);
    } catch {
      // Asked again in a second.
    }
    pollTorrent(hash);
  }, 1000);
}

// dropTorrent removes the opened torrent from the host unless it was
// started, and stops the polling.
function dropTorrent() {
  torrentGen++;
  window.clearTimeout(torrentPoll);
  const hash = torrent?.hash ?? "";
  torrent = null;
  if (hash !== "") void Todown.CancelTorrent(hash).catch(() => {});
}

async function startTorrent() {
  const t = torrent;
  if (busy || !t || t.hash === "") return;
  setText("torrent-error", "");
  setBusy("torrent-download", true, view?.texts.starting ?? "…");
  torrentStarting = true;
  try {
    await Todown.StartTorrent(t.hash, torrentParent, $<HTMLInputElement>("torrent-link").value);
    window.clearTimeout(torrentPoll);
    torrent = null; // started: closing no longer removes it
    torrentStarting = false;
    closeAdd();
    await refresh();
  } catch (err) {
    setText("torrent-error", "⚠ " + message(err));
  } finally {
    torrentStarting = false;
    setBusy("torrent-download", false, "");
  }
}

$("torrent-choose").addEventListener("click", async () => {
  if (!torrent || torrent.hash === "") return;
  try {
    const loc = await Todown.ChooseTorrentLocation(torrentParent);
    if (loc.parent !== "") {
      torrentParent = loc.parent;
      setTorrentLocation(loc.location);
    }
  } catch (err) {
    setText("torrent-error", "⚠ " + message(err));
  }
});
$("torrent-step").addEventListener("submit", (e) => {
  e.preventDefault();
  startTorrent();
});
// Échap while « Télécharger » is under way: the sheet stays.
$("add-sheet").addEventListener("cancel", (e) => {
  if (torrentStarting) e.preventDefault();
});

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
  dropTorrent();
  $("downloads").focus();
});
$("add").addEventListener("click", () => openAdd());
// Return is the default button of the sheet (as on macOS), even when
// another button (« Modifier… », « Annuler ») or a film's box has the focus;
// Space presses the focused button or ticks the box.
$("add-sheet").addEventListener("keydown", (e) => {
  const t = e.target;
  const other = (t instanceof HTMLButtonElement && t.type !== "submit") || (t instanceof HTMLInputElement && t.type === "checkbox");
  if (e.key !== "Enter" || !other) return;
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

guardDrops();
fillIcons();

let dragDepth = 0;
// usable: a link (or text), not a file.
function canDrop(e: DragEvent) {
  const types = e.dataTransfer?.types ?? [];
  return !types.includes("Files") && (types.includes("text/uri-list") || types.includes("text/plain"));
}
document.addEventListener("dragenter", (e) => {
  if (!started || !canDrop(e) || textIntoField(e)) return;
  dragDepth++;
  $("drop-hint").hidden = anyDialogOpen();
});
document.addEventListener("dragleave", () => {
  dragDepth = Math.max(0, dragDepth - 1);
  if (dragDepth === 0) $("drop-hint").hidden = true;
});
document.addEventListener("dragover", (e) => {
  if (e.dataTransfer) e.dataTransfer.dropEffect = started && canDrop(e) ? "copy" : "none";
});
// guardDrops already stops the browser default; here only a usable link,
// once the onboarding is over, opens the add sheet.
document.addEventListener("drop", (e) => {
  dragDepth = 0;
  $("drop-hint").hidden = true;
  if (!started || !e.dataTransfer || !canDrop(e) || textIntoField(e)) return;
  const link = droppedLink(e.dataTransfer);
  if (link === "") return;
  if (!anyDialogOpen() || $<HTMLDialogElement>("add-sheet").open) openAdd(link);
});

// --- Films not downloaded ---

const missingSel = new Selection(() => paintMissing());
let missingIds: string[] = [];

let shownMissing = "";

function renderMissing() {
  const m = view?.missing;
  const box = $("missing-list");
  if (!m) return;
  missingIds = (m.groups ?? []).flatMap((g) => (g.films ?? []).map((f) => f.id));
  missingSel.setIds(missingIds);
  const key = JSON.stringify([m, busy]);
  if (key === shownMissing) return;
  shownMissing = key;
  box.replaceChildren(
    ...(m.groups ?? []).map((g) => {
      const section = el("section", "missing-group");
      const head = el("div", "missing-head");
      const retry = el("button", "link", view!.texts.retry_list);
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
        if (f.can_add) {
          // Found on Internet Archive by its title: the add sheet shows the
          // version to check, and adds it into the list folder.
          const check = el("button", "link", view!.texts.check_and_add);
          check.type = "button";
          check.disabled = busy;
          check.addEventListener("click", () => {
            $<HTMLDialogElement>("missing-sheet").close();
            openAdd(f.link, f.id);
          });
          row.append(check);
        }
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
  // A button (« Vérifier et ajouter », « Réessayer la liste ») leaves the
  // selection as it is.
  if (e.button !== 0 || (e.target as HTMLElement).closest("button")) return;
  const r = (e.target as HTMLElement).closest<HTMLElement>(".missing-row");
  if (r) missingSel.click(r.dataset.id!, e);
  else missingSel.clear();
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
// Return is OK, the default button (as on macOS).
// Return on another focused button presses that button.
$("missing-sheet").addEventListener("keydown", (e) => {
  if (e.key !== "Enter") return;
  const b = (e.target as HTMLElement).closest("button");
  if (b && b.id !== "missing-ok") return;
  e.preventDefault();
  $<HTMLDialogElement>("missing-sheet").close();
});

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
// A todown:// link (betterboxd « Download with todown ») opens the add sheet
// on its film or list. It waits in the app until the main window is there
// (onboarding first).
async function openPendingLink() {
  // Another dialog open: the link stays in the app until the next one.
  if (!started || (anyDialogOpen() && !$<HTMLDialogElement>("add-sheet").open)) return;
  const link = await Todown.TakeLink();
  if (link === "") return;
  if (isTorrentPath(link)) void openTorrent(link);
  else openAdd(link);
}
Events.On(LinkOpen, () => void openPendingLink());
Events.On(MenuDeleteSelection, () => {
  if (started) requestDelete();
});

// --- Update (offered by Go at launch, every 24 h, or from the settings) ---

let offer: Offer | null = null;
let updating = false;
// dismissed: the version closed with Échap (no « Plus tard »); the pending
// offer is not shown again on focus, only by the next check.
let dismissed = "";

// renderNotes shows the release notes as text, "- " lines as a list.
function renderNotes(notes: string) {
  const box = $("update-notes");
  box.replaceChildren();
  let list: HTMLUListElement | null = null;
  for (const raw of notes.split(/\r?\n/)) {
    const line = raw.trim();
    if (line.startsWith("- ")) {
      if (!list) list = box.appendChild(el("ul"));
      list.append(el("li", "", line.slice(2)));
    } else {
      list = null;
      if (line !== "") box.append(el("p", "", line));
    }
  }
  box.hidden = box.childElementCount === 0;
}

function showOffer(o: Offer) {
  const d = $<HTMLDialogElement>("update-sheet");
  if (updating || (d.open && offer?.version === o.version)) return;
  offer = o;
  $("update-title").textContent = o.title;
  renderNotes(o.notes);
  $("update-progress").hidden = true;
  $("update-actions").hidden = false;
  setText("update-error", "");
  if (!d.open) d.showModal();
}

// showPending shows the offer an automatic check found while the window was
// closed or hidden (its event reached no one).
async function showPending() {
  try {
    const o = await Updates.Pending();
    if (o && o.version !== dismissed) showOffer(o);
  } catch {
    // Shown again at the next focus or check.
  }
}

$("update-later").addEventListener("click", async () => {
  const d = $<HTMLDialogElement>("update-sheet");
  if (offer) {
    try {
      await Updates.Later(offer.version);
    } catch (err) {
      setText("update-error", message(err));
      return;
    }
  }
  d.close();
});
$("update-install").addEventListener("click", async () => {
  updating = true;
  setText("update-error", "");
  $("update-actions").hidden = true;
  $("update-progress").hidden = false;
  $("update-progress-fill").style.width = "0%";
  $("update-progress-text").textContent = "Téléchargement…";
  try {
    await Updates.Install(); // quits todown once the new version is in place
  } catch (err) {
    $("update-progress").hidden = true;
    $("update-actions").hidden = false;
    setText("update-error", message(err));
  } finally {
    updating = false;
  }
});
// No closing while it installs.
$("update-sheet").addEventListener("cancel", (e) => {
  if (updating) e.preventDefault();
  else if (offer) dismissed = offer.version;
});
Events.On(UpdateOffer, (ev) => {
  dismissed = "";
  showOffer(ev.data);
});
window.addEventListener("focus", () => void showPending());
document.addEventListener("visibilitychange", () => {
  if (!document.hidden) void showPending();
});
void showPending();
Events.On(UpdateProgress, (ev) => {
  const p = ev.data;
  if (p.total > 0) {
    $("update-progress-fill").style.width = Math.min(100, Math.round((p.done / p.total) * 100)) + "%";
  }
  $("update-progress-text").textContent = p.total > 0 && p.done >= p.total ? "Installation…" : "Téléchargement…";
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
  void openPendingLink();
}
