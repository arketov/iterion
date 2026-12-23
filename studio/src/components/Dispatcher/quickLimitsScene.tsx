// What the acceptance tests of the quick limits mount: the dispatcher bar and
// board columns with their limit chips in the header slot, as the Board page
// puts them together, and the way a test finds its way around them. The server
// behind them is the fake one of quickLimitsTestKit.

import { QueryClientProvider, type QueryClient } from "@tanstack/react-query";
import { screen, within } from "@testing-library/react";

import type { NativeState } from "@/api/native";
import DispatcherControlBar from "@/components/shared/DispatcherControlBar";
import { Column } from "@/views/Board/Column";

import ColumnLimitControl from "./ColumnLimitControl";

const nothing = () => {};

interface SceneProps {
  client: QueryClient;
  /** The columns of the board, left to right. */
  columns: NativeState[];
  /** Whether the dispatcher bar is there; without it nothing polls. */
  bar?: boolean;
  pollIntervalMs?: number;
}

export function QuickLimitScene({ client, columns, bar = true, pollIntervalMs }: SceneProps) {
  return (
    <QueryClientProvider client={client}>
      {bar && (
        <div data-surface="bar">
          <DispatcherControlBar onOpenSettings={nothing} pollIntervalMs={pollIntervalMs} />
        </div>
      )}
      {columns.map((s) => (
        <div key={s.name} data-surface={`column ${s.name}`}>
          <Column
            name={s.name}
            display={s.display ?? s.name}
            terminal={!!s.terminal}
            eligible={!!s.eligible}
            color="#888888"
            issues={[]}
            selectedIds={new Set()}
            runningByIssue={new Map()}
            retryingByIssue={new Map()}
            skipByIssue={new Map()}
            onDrop={nothing}
            onClickCard={nothing}
            onDragStartCard={nothing}
            onOpenCard={nothing}
            onSelectColumn={nothing}
            onLabelClick={nothing}
            activeLabels={new Set()}
            onCancelRun={nothing}
            onOpenRun={nothing}
            onEditColumn={nothing}
            headerSlot={
              <ColumnLimitControl
                name={s.name}
                label={s.display ?? s.name}
                eligible={!!s.eligible}
              />
            }
          />
        </div>
      ))}
    </QueryClientProvider>
  );
}

/** The bar or one column, as a whole. */
export const surface = (which: "bar" | `column ${string}`) =>
  document.querySelector<HTMLElement>(`[data-surface="${which}"]`)!;

/** One limit of the scene: its texts and its chip. */
export interface Target {
  title: string;
  subject: string;
  chip: () => HTMLElement;
}

export const GLOBAL: Target = {
  title: "Global dispatch limit",
  subject: "global dispatch limit",
  chip: () => screen.getByRole("button", { name: /^Global dispatch limit/ }),
};

export function columnTarget(label: string): Target {
  return {
    title: `Dispatch limit for ${label}`,
    subject: `dispatch limit for ${label}`,
    chip: () => screen.getByRole("button", { name: new RegExp(`^Dispatch limit for ${label}:`) }),
  };
}

export const columnChips = () => screen.queryAllByRole("button", { name: /^Dispatch limit for / });

/** The open popover of a limit. */
export const popover = (target: Target) =>
  within(screen.getByRole("dialog", { name: target.title }));

export const nameOf = (target: Target) => target.chip().getAttribute("aria-label");

/** The description of a control, as its aria-describedby gives it. */
export function describedText(el: Element): string | null {
  const id = el.getAttribute("aria-describedby");
  return id === null ? null : (document.getElementById(id)?.textContent ?? null);
}
