// The settings window. Like the rest of the app it shows what the Go
// service gives (SettingsView) and calls it.
import "./style.css";
import { Browser, Events } from "@wailsio/runtime";
import { Setup, Updates, type SettingsView } from "./bindings/github.com/abroudoux/todown/desktop";
import { SetupProgress } from "./bindings/events";
import { guardDrops } from "./nodrop";
import { showCommand, wireCopy } from "./copy";

guardDrops();

const SIGNUP_URL = "https://www.opensubtitles.com/fr/users/sign_up";

const $ = <T extends HTMLElement = HTMLElement>(id: string) => document.getElementById(id) as T;

function message(err: unknown): string {
  if (err && typeof err === "object" && "message" in err) {
    return String((err as { message: unknown }).message);
  }
  return String(err);
}

function setText(id: string, text: string) {
  const e = $(id);
  e.textContent = text;
  e.hidden = text === "";
}

let view: SettingsView | null = null;
let reinstalling = false;
// « Modifier » next to a saved password: the field is open for a new one.
let changingPass = false;

async function refresh() {
  try {
    view = await Setup.Settings();
    render();
    $("settings-loading").hidden = true;
    $("settings-body").hidden = false;
    setText("settings-error", "");
  } catch (err) {
    $("settings-loading").hidden = true;
    setText("settings-error", "Impossible de joindre todown : " + message(err));
  }
}

function render() {
  const v = view!;
  // LRM marks keep the slashes in place in the right-to-left field.
  $("films-dir").textContent = "‎" + v.films_dir_shown + "‎";
  $("films-dir").title = v.films_dir;
  setText("films-dir-error", v.films_dir_error);
  $("films-dir-hint").textContent = v.films_dir_hint;

  $("account").textContent = v.account;
  $("account-storage").textContent = v.storage_label;
  $("account-delete").hidden = !v.can_delete_account;
  $("apikey-line").hidden = !v.can_clear_api_key;
  $("apikey-hint").hidden = !v.can_clear_api_key;
  $("apikey").textContent = v.api_key_label;
  $("apikey-hint").textContent = v.api_key_hint;
  $("apikey-clear").textContent = v.clear_api_key_text;
  $("account-form").hidden = !v.can_edit_account;
  $("account-apikey-label").hidden = !v.ask_api_key;
  // Signed in: no more « Créer un compte » / « Créer une clé API ».
  const signedIn = v.account_state === "configured" && v.account_user !== "";
  $("account-signup").hidden = signedIn;
  $("account-apikey-link").hidden = !v.ask_api_key || signedIn;
  // Saved secrets are never sent back to the page: shown masked, an empty
  // field keeps them.
  const MASK = "••••••••••••";
  const key = $<HTMLInputElement>("account-apikey");
  key.placeholder = v.has_api_key ? MASK : "Sans clé, pas de sous-titres";
  key.title = v.has_api_key ? "Déjà enregistrée : laisse vide pour la garder" : "";
  passField();
  $("account-hint").textContent = v.account_hint;
  const user = $<HTMLInputElement>("account-user");
  if (document.activeElement !== user && user.value === "") user.value = v.account_user;

  const list = $("tools-list");
  list.replaceChildren(
    ...(v.tools ?? []).map((t) => {
      const li = document.createElement("li");
      const left = document.createElement("div");
      const name = document.createElement("div");
      name.className = "name";
      name.textContent = t.name;
      const detail = document.createElement("div");
      detail.className = "muted small-line";
      detail.textContent = t.detail;
      left.append(name, detail);
      const state = document.createElement("span");
      state.className = "state " + t.status;
      state.textContent = t.label;
      li.append(left, state);
      return li;
    }),
  );
  setText("tools-message", v.tools_message);
  showCommand(v.tools_command, v.tools_after);
  $<HTMLButtonElement>("tools-reinstall").disabled = !v.can_reinstall || reinstalling;
  $("tools-reinstall-help").textContent = v.reinstall_help;

  const auto = $<HTMLInputElement>("autostart");
  auto.checked = v.autostart;
  auto.disabled = !v.autostart_available;
  $("autostart-note").textContent = v.autostart_note;

  const engines = $("engines");
  engines.replaceChildren(
    ...(v.engines ?? []).map((o) => {
      const label = document.createElement("label");
      label.className = "line radio-line";
      const input = document.createElement("input");
      input.type = "radio";
      input.name = "engine";
      input.value = o.value;
      input.checked = o.value === v.engine;
      input.addEventListener("change", () => setEngine(o.value));
      const text = document.createElement("div");
      const title = document.createElement("div");
      title.className = "name";
      title.textContent = o.label;
      const help = document.createElement("div");
      help.className = "muted small-line";
      help.textContent = o.help;
      text.append(title, help);
      label.append(input, text);
      return label;
    }),
  );
  $("engine-note").textContent = v.engine_note;
  setText("engine-pending", v.engine_pending);

  $("version").textContent = v.version_label;
  $("update-check").hidden = !v.can_check_update;
}

// « Rechercher une mise à jour »: an offer opens in the main window (Go
// shows it), otherwise todown is up to date or the error is shown.
$("update-check").addEventListener("click", async () => {
  const button = $<HTMLButtonElement>("update-check");
  setText("update-uptodate", "");
  setText("update-error", "");
  button.disabled = true;
  try {
    const offer = await Updates.Check(true);
    if (!offer) setText("update-uptodate", view?.up_to_date_text ?? "");
  } catch (err) {
    setText("update-error", message(err));
  } finally {
    button.disabled = false;
  }
});

$("films-dir-choose").addEventListener("click", async () => {
  setText("films-dir-error", "");
  try {
    await Setup.ChooseFilmsDir();
  } catch (err) {
    await refresh();
    setText("films-dir-error", message(err));
    return;
  }
  await refresh();
});

// passField shows a saved password masked and locked (nothing to type,
// select or copy) while the identifiant is the saved one; « Modifier » or
// another identifiant opens it.
function passField() {
  const v = view;
  if (!v) return;
  const pass = $<HTMLInputElement>("account-pass");
  const user = $<HTMLInputElement>("account-user");
  const saved = v.account_state === "configured" && v.account_user !== "" && user.value.trim() === v.account_user;
  const locked = saved && !changingPass;
  if (locked) pass.value = "";
  pass.disabled = locked;
  pass.placeholder = locked ? "••••••••••••" : "";
  pass.title = locked ? "Mot de passe enregistré" : "";
  $("account-pass-change").hidden = !locked;
}
$("account-user").addEventListener("input", passField);
$("account-pass-change").addEventListener("click", (e) => {
  e.preventDefault();
  changingPass = true;
  passField();
  $<HTMLInputElement>("account-pass").focus();
});
for (const ev of ["copy", "cut", "dragstart"]) {
  $("account-pass").addEventListener(ev, (e) => e.preventDefault());
}

$("account-signup").addEventListener("click", (e) => {
  e.preventDefault();
  Browser.OpenURL(SIGNUP_URL);
});
$("account-apikey-link").addEventListener("click", (e) => {
  e.preventDefault();
  if (view) Browser.OpenURL(view.api_key_url);
});
$("account-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  setText("account-error", "");
  setText("account-ok", "");
  const pass = $<HTMLInputElement>("account-pass");
  const button = $<HTMLButtonElement>("account-save");
  button.disabled = true;
  button.textContent = view?.checking_text ?? "…";
  try {
    const key = $<HTMLInputElement>("account-apikey");
    await Setup.SetOpenSubtitles(view?.ask_api_key ? key.value : "", $<HTMLInputElement>("account-user").value, pass.value);
    key.value = "";
    changingPass = false;
    setText("account-ok", view?.saved_text ?? "");
  } catch (err) {
    setText("account-error", message(err));
  } finally {
    pass.value = ""; // never kept in the page
    button.disabled = false;
    button.textContent = view?.save_text ?? button.textContent;
    await refresh();
  }
});
$("account-delete").addEventListener("click", () => {
  const d = $<HTMLDialogElement>("delete-account");
  d.returnValue = "";
  d.showModal();
});
$("delete-account").addEventListener("close", async () => {
  if ($<HTMLDialogElement>("delete-account").returnValue !== "ok") return;
  setText("account-error", "");
  setText("account-ok", "");
  try {
    await Setup.ClearOpenSubtitles();
    $<HTMLInputElement>("account-user").value = "";
  } catch (err) {
    setText("account-error", message(err));
  }
  await refresh();
});

$("apikey-clear").addEventListener("click", async () => {
  setText("account-error", "");
  try {
    await Setup.ClearAPIKey();
  } catch (err) {
    setText("account-error", message(err));
  }
  await refresh();
});

$("tools-reinstall").addEventListener("click", async () => {
  reinstalling = true;
  setText("tools-error", "");
  $("tools-progress").hidden = false;
  $("tools-progress-fill").style.width = "0%";
  $("tools-progress-text").textContent = view?.prepare_text ?? "";
  render();
  try {
    await Setup.ReinstallTools();
  } catch (err) {
    setText("tools-error", message(err));
  } finally {
    reinstalling = false;
    $("tools-progress").hidden = true;
    await refresh();
  }
});
Events.On(SetupProgress, (ev) => {
  const p = ev.data;
  $("tools-progress-fill").style.width = p.percent + "%";
  $("tools-progress-text").textContent = p.total > 0 ? `${p.tool} — ${p.percent} %` : `${p.tool}…`;
});

$("autostart").addEventListener("change", async () => {
  setText("autostart-error", "");
  try {
    await Setup.SetAutostart($<HTMLInputElement>("autostart").checked);
  } catch (err) {
    setText("autostart-error", message(err));
  }
  await refresh();
});

async function setEngine(engine: string) {
  setText("engine-error", "");
  try {
    await Setup.SetEngine(engine);
  } catch (err) {
    setText("engine-error", message(err));
  }
  await refresh();
}

// « Désinstaller todown… »: the confirmation lists what goes; Go stops the
// downloads, removes everything but the films and quits (or returns what
// could not be removed, shown under the buttons).
let uninstalling = false;
$("uninstall").addEventListener("click", async () => {
  setText("uninstall-error", "");
  $("uninstall-busy").hidden = true;
  let plan: string[] = [];
  try {
    plan = (await Setup.UninstallPlan()) ?? [];
  } catch (err) {
    setText("uninstall-error", message(err));
  }
  $("uninstall-plan").replaceChildren(
    ...plan.map((label) => {
      const li = document.createElement("li");
      li.textContent = label;
      return li;
    }),
  );
  $<HTMLDialogElement>("uninstall-confirm").showModal();
});
$("uninstall-cancel").addEventListener("click", () => $<HTMLDialogElement>("uninstall-confirm").close());
$("uninstall-confirm").addEventListener("cancel", (e) => {
  if (uninstalling) e.preventDefault(); // Escape does not close it meanwhile
});
$("uninstall-ok").addEventListener("click", async () => {
  uninstalling = true;
  setText("uninstall-error", "");
  $("uninstall-busy").hidden = false;
  $<HTMLButtonElement>("uninstall-ok").disabled = true;
  $<HTMLButtonElement>("uninstall-cancel").disabled = true;
  try {
    await Setup.Uninstall(); // quits the app when it succeeds
  } catch (err) {
    setText("uninstall-error", message(err));
  } finally {
    uninstalling = false;
    $("uninstall-busy").hidden = true;
    $<HTMLButtonElement>("uninstall-ok").disabled = false;
    $<HTMLButtonElement>("uninstall-cancel").disabled = false;
  }
});

document.addEventListener("contextmenu", (e) => {
  if (!(e.target as HTMLElement).closest("input")) e.preventDefault();
});
window.addEventListener("focus", refresh);
refresh();

wireCopy($<HTMLButtonElement>("tools-copy"), () => view?.tools_command ?? "");
