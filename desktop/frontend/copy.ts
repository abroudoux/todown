// « Copier » next to a command: puts it on the clipboard (written only, the
// app never reads the clipboard) and says so for a moment.
import { Clipboard } from "@wailsio/runtime";

export function wireCopy(button: HTMLButtonElement, text: () => string) {
  button.addEventListener("click", async () => {
    const label = "Copier";
    try {
      await Clipboard.SetText(text());
      button.textContent = "Copié ✓";
    } catch {
      button.textContent = "Sélectionne et copie à la main";
    }
    setTimeout(() => (button.textContent = label), 2000);
  });
}

// showCommand fills the command box (hidden without a command).
export function showCommand(command: string, after: string) {
  const box = document.getElementById("tools-command-box")!;
  box.hidden = command === "";
  document.getElementById("tools-command")!.textContent = command;
  const a = document.getElementById("tools-after")!;
  a.textContent = after;
  a.hidden = after === "";
}
