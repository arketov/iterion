import {
  DRAWER_WIDTH_DEFAULT,
  DRAWER_WIDTH_STEP,
  DRAWER_WIDTH_STEP_LARGE,
  clampDrawerWidth,
  drawerWidthBounds,
  viewportWidth,
} from "../../PipelineBoard/cardDrawerWidth";
import { readNumberFlag, writeNumberFlag } from "@/lib/localStorageFlag";

// Width model for the board's task panel (FT-6). The clamping rules — 320–1400
// px, never wider than the window, a window narrower than the floor gives the
// floor way — are the /pipelines drawer's and are REUSED, not copied; only the
// storage key is the panel's own, so resizing one never moves the other.

export const TASK_PANEL_WIDTH_KEY = "board.task-panel-width";
export const TASK_PANEL_WIDTH_DEFAULT = DRAWER_WIDTH_DEFAULT;
export const TASK_PANEL_WIDTH_STEP = DRAWER_WIDTH_STEP;
export const TASK_PANEL_WIDTH_STEP_LARGE = DRAWER_WIDTH_STEP_LARGE;

export const taskPanelWidthBounds = drawerWidthBounds;
export const clampTaskPanelWidth = clampDrawerWidth;
export { viewportWidth };

// readTaskPanelWidth restores the persisted width clamped to the CURRENT
// window; a missing or non-numeric value is the default.
export function readTaskPanelWidth(viewport: number = viewportWidth()): number {
  return clampDrawerWidth(
    readNumberFlag(TASK_PANEL_WIDTH_KEY, TASK_PANEL_WIDTH_DEFAULT),
    viewport,
  );
}

export function writeTaskPanelWidth(width: number): void {
  writeNumberFlag(TASK_PANEL_WIDTH_KEY, Math.round(width));
}
