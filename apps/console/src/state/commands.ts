import { effect, keymap } from "nsh";
import { Menu } from "nsh/desktop";
import { chooseLang, lang } from "../i18n";
import { menu, PAGES, pageTitle, type Page } from "../i18n/common";
import { refresh } from "./console";
import { go, page, paletteOpen } from "./nav";
import { recheck } from "./settings";

export const PAGE_KEYS: Record<Page, string> = {
  overview: "mod+1",
  issues: "mod+2",
  implementations: "mod+3",
  sessions: "mod+4",
  runtime: "mod+5",
  settings: "mod+6",
};

export const SETTINGS_KEY = "mod+,";
export const REFRESH_KEY = "mod+r";
export const PALETTE_KEY = "mod+k";

export function refreshAll(): void {
  refresh();
  if (page() === "settings") void recheck();
}

export function togglePalette(): void {
  paletteOpen.update((open) => !open);
}

export function installCommands(): void {
  for (const target of PAGES) keymap.bind(PAGE_KEYS[target], () => go(target), { scope: "app" });
  keymap.bind(SETTINGS_KEY, () => go("settings"), { scope: "app" });
  keymap.bind(REFRESH_KEY, () => refreshAll(), { scope: "app" });
  keymap.bind(PALETTE_KEY, () => togglePalette(), { scope: "app" });
  effect(() => {
    const current = lang();
    Menu.setApplicationMenu([
      {
        label: "Meerkat",
        submenu: [
          { role: "about", label: menu.about() },
          { type: "separator" },
          { label: menu.settings(), shortcut: SETTINGS_KEY, onSelect: () => go("settings") },
          { type: "separator" },
          { role: "hide", label: menu.hide() },
          { role: "hideOthers", label: menu.hideOthers() },
          { role: "showAll", label: menu.showAll() },
          { type: "separator" },
          { role: "quit", label: menu.quit() },
        ],
      },
      {
        label: menu.edit(),
        submenu: [
          { role: "undo", label: menu.undo() },
          { role: "redo", label: menu.redo() },
          { type: "separator" },
          { role: "cut", label: menu.cut() },
          { role: "copy", label: menu.copy() },
          { role: "paste", label: menu.paste() },
          { role: "selectAll", label: menu.selectAll() },
        ],
      },
      {
        label: menu.view(),
        submenu: [
          { label: menu.commandPalette(), shortcut: PALETTE_KEY, onSelect: togglePalette },
          { label: menu.refresh(), shortcut: REFRESH_KEY, onSelect: refreshAll },
          { type: "separator" },
          { label: "中文", checked: current === "zh", onSelect: () => chooseLang("zh") },
          { label: "English", checked: current === "en", onSelect: () => chooseLang("en") },
          { type: "separator" },
          { role: "toggleFullScreen", label: menu.fullScreen() },
        ],
      },
      {
        label: menu.go(),
        submenu: PAGES.map((target) => ({ label: pageTitle(target), shortcut: PAGE_KEYS[target], onSelect: () => go(target) })),
      },
      {
        label: menu.window(),
        submenu: [
          { role: "minimize", label: menu.minimize() },
          { role: "zoom", label: menu.zoom() },
          { type: "separator" },
          { role: "close", label: menu.close() },
        ],
      },
    ]);
  });
}
