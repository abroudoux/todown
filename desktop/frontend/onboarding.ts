// First-launch onboarding. It only shows the state the Go service gives and
// calls it: every rule (what is installed, which folder, when Finish is
// allowed) lives in Go.
import "./style.css";
import { Browser, Events } from "@wailsio/runtime";
import { Setup, type OnboardingState } from "./bindings/github.com/abroudoux/todown/desktop";
import { SetupProgress } from "./bindings/events";

const SIGNUP_URL = "https://www.opensubtitles.com/fr/users/sign_up";

type Screen = "loading" | "tools" | "folder" | "account" | "ready" | "home";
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
      label.className = "state" + (t.installed ? " ok" : t.label === "non disponible" ? " ko" : "");
      label.textContent = t.label;
      li.append(name, label);
      return li;
    }),
  );
  $("tools-message").textContent = state.tools_message;
  $("tools-message").hidden = state.tools_message === "";
  $<HTMLButtonElement>("tools-install").hidden = !state.can_install || state.tools_ready;
  $<HTMLButtonElement>("tools-install").disabled = installing;
  $<HTMLButtonElement>("tools-recheck").hidden = state.tools_message === "";
  $<HTMLButtonElement>("tools-next").disabled = !state.tools_ready || installing;
}

async function install() {
  installing = true;
  setError("tools-error-text", "");
  $("tools-error").hidden = true;
  $("tools-progress").hidden = false;
  $("tools-progress-fill").style.width = "0%";
  $("tools-progress-text").textContent = "Préparation…";
  renderTools();
  try {
    await Setup.InstallMissing();
  } catch (err) {
    $("tools-error-text").textContent = message(err);
    $("tools-error").hidden = false;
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
$("tools-retry").addEventListener("click", install);
$("tools-recheck").addEventListener("click", () =>
  busy($<HTMLButtonElement>("tools-recheck"), "Vérification…", refresh).catch((err) => {
    $("tools-error-text").textContent = message(err);
    $("tools-error").hidden = false;
  }),
);
$("tools-next").addEventListener("click", () => show("folder"));

// --- 2. Dossier des films ---

function renderFolder() {
  if (!state) return;
  // LRM marks: the field is right-to-left (to keep the end of a long path
  // visible), they keep the slashes in place.
  $("folder-path").textContent = "‎" + state.films_dir + "‎";
  $("folder-path").title = state.films_dir;
}

$("folder-choose").addEventListener("click", async () => {
  setError("folder-error", "");
  try {
    await busy($<HTMLButtonElement>("folder-choose"), "Choisir…", () => Setup.ChooseFilmsDir());
    await refresh();
  } catch (err) {
    setError("folder-error", message(err));
  }
});
$("folder-back").addEventListener("click", () => show("tools"));
$("folder-next").addEventListener("click", async () => {
  if (!state) return;
  setError("folder-error", "");
  try {
    await busy($<HTMLButtonElement>("folder-next"), "Vérification…", () => Setup.SetFilmsDir(state!.films_dir));
    await refresh();
    show("account");
  } catch (err) {
    setError("folder-error", message(err));
  }
});

// --- 3. Compte OpenSubtitles ---

$("account-signup").addEventListener("click", (e) => {
  e.preventDefault();
  Browser.OpenURL(SIGNUP_URL);
});
$("account-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  setError("account-error", "");
  const user = $<HTMLInputElement>("account-user").value;
  const pass = $<HTMLInputElement>("account-pass").value;
  if (user.trim() === "" && pass === "" && state?.opensubtitles === "configured") {
    show("ready");
    return;
  }
  try {
    await busy($<HTMLButtonElement>("account-next"), "Vérification…", () => Setup.SetOpenSubtitles(user, pass));
    $<HTMLInputElement>("account-pass").value = "";
    await refresh();
    show("ready");
  } catch (err) {
    setError("account-error", message(err));
  }
});
$("account-skip").addEventListener("click", async () => {
  setError("account-error", "");
  try {
    await Setup.Skip();
    show("ready");
  } catch (err) {
    setError("account-error", message(err));
  }
});

// --- 4. C'est prêt ---

$("ready-start").addEventListener("click", async () => {
  setError("ready-error", "");
  try {
    await busy($<HTMLButtonElement>("ready-start"), "Un instant…", () => Setup.Finish());
    show("home");
  } catch (err) {
    setError("ready-error", message(err));
  }
});

// --- Démarrage ---

async function start() {
  show("loading");
  $("loading-error").hidden = true;
  $("loading-retry").hidden = true;
  $("loading-text").hidden = false;
  try {
    const s = await refresh();
    show(s.done ? "home" : "tools");
  } catch (err) {
    $("loading-text").hidden = true;
    setError("loading-error", "Impossible de démarrer todown : " + message(err));
    $("loading-retry").hidden = false;
  }
}

$("loading-retry").addEventListener("click", start);
start();
