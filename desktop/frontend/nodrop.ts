// Nothing dropped on a window may navigate the webview away (the browser
// default for a dropped file or link). A text field still takes dropped
// text; everything else is refused here, and the main window handles the
// Letterboxd links it wants itself.

export function textIntoField(e: DragEvent): boolean {
  const types = e.dataTransfer?.types ?? [];
  const field = (e.target as HTMLElement | null)?.closest?.("input, textarea");
  return !!field && !types.includes("Files") && (types.includes("text/plain") || types.includes("text/uri-list"));
}

export function guardDrops() {
  for (const type of ["dragover", "drop"] as const) {
    document.addEventListener(
      type,
      (e) => {
        if (!textIntoField(e)) e.preventDefault();
      },
      { capture: true },
    );
  }
}
