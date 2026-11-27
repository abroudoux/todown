// First-launch onboarding, then the main window (main.ts). It only shows the state the Go service gives and
// calls it: every rule (what is installed, which folder, when Finish is
// allowed) lives in Go.
import "./style.css";
import { Browser, Events } from "@wailsio/runtime";
import { Setup, type OnboardingState } from "./bindings/github.com/abroudoux/todown/desktop";
import { SetupProgress } from "./bindings/events";
import { enterMain } from "./main";
import { showCommand, wireCopy } from "./copy";

const SIGNUP_URL = "https://www.opensubtitles.com/fr/users/sign_up";

type Screen = "loading" | "tools" | "folder" | "account" | "ready";
const STEPS: Screen[] = ["tools", "folder", "account", "ready"];

const $ = <T extends HTMLElement = HTMLElement>(id: string) => document.getElementById(id) as T;

let state: OnboardingState | null = null;
let installing = false;

function message(err: unknown): string {
  if (err && typeof err === "object" && "message" in err) {
    return String((err as { message: unknown }).message);
  }
  return String(err);
}

function show(screen: Screen) {
  document.querySelectorAll<HTMLElement>(".screen").forEach((s) => (s.hidden = s.id !== screen));
  const step = STEPS.indexOf(screen);
  $("steps").hidden = step < 0;
  $("steps").querySelectorAll("li").forEach((li, i) => li.classList.toggle("on", i <= step));
}

function setError(id: string, text: string) {
  const el = $(id);
  el.textContent = text;
  el.hidden = text === "";
}

// busy disables a button while a call runs, with a label meanwhile.
async function busy<T>(button: HTMLButtonElement, label: string, run: () => Promise<T>): Promise<T> {
  const before = button.textContent;
  button.disabled = true;
  button.textContent = label;
  try {
    return await run();
  } finally {
    button.disabled = false;
    button.textContent = before;
  }
}

async function refresh(): Promise<OnboardingState> {
  state = await Setup.State();
  renderTools();
  renderFolder();
  $("account-configured").hidden = state.opensubtitles !== "configured";
  renderAPIKey();
  return state;
}

// --- 1. Outils ---

function renderTools() {
  if (!state) return;
  const list = $("tools-list");
  list.replaceChildren(
    ...(state.tools ?? []).map((t) => {
      const li = document.createElement("li");
      const name = document.createElement("span");
      name.className = "name";
      name.textContent = t.name;
      const label = document.createElement("span");
      label.className = "state " + t.status;
      label.textContent = t.label;
      li.append(name, label);
      return li;
    }),
  );
  $("tools-message").textContent = state.tools_message;
  $("tools-message").hidden = state.tools_message === "";
  showCommand(state.tools_command, state.tools_after);
  $<HTMLButtonElement>("tools-install").hidden = !state.can_install || state.tools_ready;
  $<HTMLButtonElement>("tools-install").disabled = installing;
  $<HTMLButtonElement>("tools-recheck").hidden = state.tools_message === "";
  $<HTMLButtonElement>("tools-next").disabled = !state.tools_ready || installing;
}

// toolsError shows « <message> — Réessayer » under the tools ("" hides it).
function toolsError(text: string) {
  $("tools-error-text").textContent = text;
  $("tools-error").hidden = text === "";
}

async function install() {
  installing = true;
  toolsError("");
  $("tools-progress").hidden = false;
  $("tools-progress-fill").style.width = "0%";
  $("tools-progress-text").textContent = "Préparation…";
  renderTools();
  try {
    await Setup.InstallMissing();
  } catch (err) {
    toolsError(message(err));
  } finally {
    installing = false;
    $("tools-progress").hidden = true;
    await refresh().catch(() => {});
  }
}

Events.On(SetupProgress, (ev) => {
  const p = ev.data;
  $("tools-progress-fill").style.width = p.percent + "%";
  $("tools-progress-text").textContent = p.total > 0 ? `${p.tool} — ${p.percent} %` : `${p.tool}…`;
});

$("tools-install").addEventListener("click", install);
wireCopy($<HTMLButtonElement>("tools-copy"), () => state?.tools_command ?? "");
$("tools-retry").addEventListener("click", install);
$("tools-recheck").addEventListener("click", () => {
  toolsError("");
  busy($<HTMLButtonElement>("tools-recheck"), "Vérification…", refresh).catch((err) => toolsError(message(err)));
});
$("tools-next").addEventListener("click", () => show("folder"));

// --- 2. Dossier des films ---

function renderFolder() {
  if (!state) return;
  // LRM marks: the field is right-to-left (to keep the end of a long path
  // visible), they keep the slashes in place.
  $("folder-path").textContent = "‎" + state.films_dir + "‎";
  $("folder-path").title = state.films_dir;
  setError("folder-error", state.films_dir_error);
}

$("folder-choose").addEventListener("click", async () => {
  try {
    const dir = await busy($<HTMLButtonElement>("folder-choose"), "Choisir…", () => Setup.ChooseFilmsDir());
    if (dir !== "") await refresh();
  } catch (err) {
    setError("folder-error", message(err));
  }
});
$("folder-back").addEventListener("click", () => show("tools"));
$("folder-next").addEventListener("click", async () => {
  if (!state) return;
  try {
    await busy($<HTMLButtonElement>("folder-next"), "Vérification…", () => Setup.SetFilmsDir(state!.films_dir));
    await refresh();
    show("account");
  } catch (err) {
    setError("folder-error", message(err));
  }
});

// --- 3. Compte OpenSubtitles ---

// renderAPIKey shows the API key field and how to create one when this
// build has no key of its own.
function renderAPIKey() {
  if (!state) return;
  const ask = state.ask_api_key;
  $("account-apikey-help").hidden = !ask;
  $("account-apikey-label").hidden = !ask;
  $<HTMLInputElement>("account-apikey").placeholder = state.has_api_key ? "Déjà enregistrée : laisse vide pour la garder" : "";
  $("account-skip").textContent = ask
    ? "Passer (sans sous-titres, à configurer plus tard dans les Réglages)"
    : "Passer (à configurer plus tard dans les Réglages)";
}

// leaveAccount clears the password (never kept in the page) and goes on.
function leaveAccount(to: Screen) {
  $<HTMLInputElement>("account-pass").value = "";
  $<HTMLInputElement>("account-apikey").value = "";
  setError("account-error", "");
  show(to);
}

for (const id of ["account-signup", "account-signup-2"]) {
  $(id).addEventListener("click", (e) => {
    e.preventDefault();
    Browser.OpenURL(SIGNUP_URL);
  });
}
$("account-apikey-link").addEventListener("click", (e) => {
  e.preventDefault();
  if (state) Browser.OpenURL(state.api_key_url);
});
$("account-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  setError("account-error", "");
  const user = $<HTMLInputElement>("account-user").value;
  const pass = $<HTMLInputElement>("account-pass").value;
  const key = state?.ask_api_key ? $<HTMLInputElement>("account-apikey").value : "";
  try {
    await busy($<HTMLButtonElement>("account-next"), "Vérification…", () => Setup.SetOpenSubtitles(key, user, pass));
    await refresh();
    leaveAccount("ready");
  } catch (err) {
    setError("account-error", message(err));
  }
});
$("account-back").addEventListener("click", () => leaveAccount("folder"));
$("account-skip").addEventListener("click", async () => {
  setError("account-error", "");
  try {
    await Setup.Skip();
    leaveAccount("ready");
  } catch (err) {
    setError("account-error", message(err));
  }
});

// --- 4. C'est prêt ---

$("ready-back").addEventListener("click", () => {
  setError("ready-error", "");
  show("account");
});

$("ready-start").addEventListener("click", async () => {
  setError("ready-error", "");
  try {
    await busy($<HTMLButtonElement>("ready-start"), "Un instant…", () => Setup.Finish());
    enterMain();
  } catch (err) {
    setError("ready-error", message(err));
  }
});

// --- Démarrage ---

// While an older todown is being taken over (Go), the loading screen says
// what is going on (« Arrêt de l'ancien suivi de todown… »).
async function watchMigration(stop: { done: boolean }) {
  while (!stop.done) {
    try {
      const m = await Setup.Migration();
      if (!m.running) return;
      if (!stop.done) $("loading-text").textContent = m.message;
    } catch {
      return;
    }
    await new Promise((r) => setTimeout(r, 500));
  }
}

async function start() {
  show("loading");
  $("loading-error").hidden = true;
  $("loading-retry").hidden = true;
  $("loading-text").hidden = false;
  const migration = { done: false };
  watchMigration(migration);
  try {
    const s = await refresh();
    migration.done = true;
    $("loading-text").textContent = "Démarrage de todown…";
    if (s.done) enterMain();
    else show("tools");
  } catch (err) {
    migration.done = true;
    $("loading-text").hidden = true;
    setError("loading-error", "Impossible de démarrer todown : " + message(err));
    $("loading-retry").hidden = false;
  }
}

$("loading-retry").addEventListener("click", start);
start();
