// @vitest-environment jsdom
import { beforeEach, describe, expect, it } from "vitest";

import { DRAWER_WIDTH_KEY } from "../../PipelineBoard/cardDrawerWidth";

import {
  TASK_PANEL_WIDTH_DEFAULT,
  TASK_PANEL_WIDTH_KEY,
  clampTaskPanelWidth,
  readTaskPanelWidth,
  taskPanelWidthBounds,
  writeTaskPanelWidth,
} from "./taskPanelWidth";

beforeEach(() => window.localStorage.clear());

describe("task panel width", () => {
  it("has its own storage key, separate from the /pipelines drawer's", () => {
    expect(TASK_PANEL_WIDTH_KEY).toBe("board.task-panel-width");
    expect(TASK_PANEL_WIDTH_KEY).not.toBe(DRAWER_WIDTH_KEY);
    writeTaskPanelWidth(700);
    expect(window.localStorage.getItem("board.task-panel-width")).toBe("700");
    expect(window.localStorage.getItem(DRAWER_WIDTH_KEY)).toBeNull();
  });

  it("starts at 448 px when nothing is stored or the value is not a number", () => {
    expect(TASK_PANEL_WIDTH_DEFAULT).toBe(448);
    expect(readTaskPanelWidth(1920)).toBe(448);
    window.localStorage.setItem(TASK_PANEL_WIDTH_KEY, "wide");
    expect(readTaskPanelWidth(1920)).toBe(448);
  });

  it("is bounded to 320–1400 px and never wider than the window", () => {
    expect(taskPanelWidthBounds(1920)).toEqual({ min: 320, max: 1400 });
    expect(clampTaskPanelWidth(100, 1920)).toBe(320);
    expect(clampTaskPanelWidth(5000, 1920)).toBe(1400);
    expect(clampTaskPanelWidth(1200, 900)).toBe(900);
    window.localStorage.setItem(TASK_PANEL_WIDTH_KEY, "1300");
    expect(readTaskPanelWidth(1000)).toBe(1000);
  });

  it("takes the whole window when the window is narrower than the floor", () => {
    expect(clampTaskPanelWidth(448, 300)).toBe(300);
    expect(taskPanelWidthBounds(300)).toEqual({ min: 300, max: 300 });
  });
});
