// The shared reading of the WEEEK binding state (R1) — one source for the page,
// the board's chip, the card badges and the card window's section, so the four
// places never disagree and never multiply requests (spec/screens.md, "Опрос
// состояния", "Время, часы и порядок ответов").
//
// Rules this store owns:
//   - Polling: 15 s from the END of the previous read while the tab is visible
//     and no operator request is running; never more often than every 10 s;
//     a hidden tab does not poll and reads at once on return when the last read
//     is older than 10 s; after a failed read the period doubles (30, 60, cap
//     60 s) and returns to 15 s after a good one.
//   - Order of answers: every read and every operator request takes a number
//     when it STARTS; a document is shown only when its request started later
//     than the one already shown, so a late poll never rolls back the answer to
//     an action. An identical document is not re-delivered (same reference).
//   - First read: `404` without a code is "the server has no integration"
//     (phase `unsupported`, never polled); any other failure is phase `error`
//     with "Retry". After a good read a failed poll only marks the reading
//     stale and keeps the documents — including a 404 without a code, which is
//     a rolling update, not "no binding".
//   - Operator requests (R2, R6–R10) carry the fresh document themselves: no
//     separate read follows them, except where the answer is unknowable (no
//     response, binding_not_found/binding_exists, 403).

import {
  classifyWeeekFailure,
  getWeeekState,
  type WeeekFailure,
  type WeeekStateDocument,
} from "@/api/weeek";

export const POLL_PERIOD_MS = 15_000;
export const POLL_MIN_GAP_MS = 10_000;
export const POLL_MAX_PERIOD_MS = 60_000;

export type StatusPhase = "idle" | "loading" | "ready" | "error" | "unsupported";

export interface StatusSnapshot {
  /** The binding key being read: the team id, or "local"; null when none. */
  key: string | null;
  phase: StatusPhase;
  /** The last accepted document; null before the first good read. */
  doc: WeeekStateDocument | null;
  /** Browser clock of the last good read (ms), for "Status as of". */
  lastOkAt: number | null;
  /** The last poll failed after a good read: the shown document may be old. */
  stale: boolean;
  /** Why the first read failed (phase `error`). */
  failure: WeeekFailure | null;
  /** The binding disappeared while the page showed it (S2). */
  removedElsewhere: boolean;
  /** A write answered 403: the role was lowered, the page is read-only (S3). */
  forbiddenOnWrite: boolean;
}

export interface StatusDeps {
  fetchState: (key: string) => Promise<WeeekStateDocument>;
  now: () => number;
  isHidden: () => boolean;
  setTimer: (fn: () => void, ms: number) => unknown;
  clearTimer: (handle: unknown) => void;
}

const realDeps: StatusDeps = {
  fetchState: getWeeekState,
  now: () => Date.now(),
  isHidden: () => typeof document !== "undefined" && document.visibilityState === "hidden",
  setTimer: (fn, ms) => globalThis.setTimeout(fn, ms),
  clearTimer: (h) => globalThis.clearTimeout(h as ReturnType<typeof setTimeout>),
};

const EMPTY: StatusSnapshot = {
  key: null,
  phase: "idle",
  doc: null,
  lastOkAt: null,
  stale: false,
  failure: null,
  removedElsewhere: false,
  forbiddenOnWrite: false,
};

/** Result of an operator request. */
export type OperationResult<T = WeeekStateDocument | void> =
  | { ok: true; value: T }
  | { ok: false; failure: WeeekFailure };

export type OperationOptions = {
  /** The request removes the binding on purpose (R10): not "removed elsewhere". */
  removesBinding?: boolean;
};

function sameDocument(a: WeeekStateDocument | null, b: WeeekStateDocument): boolean {
  return a !== null && JSON.stringify(a) === JSON.stringify(b);
}

export class WeeekStatusStore {
  private snap: StatusSnapshot = EMPTY;
  private readonly listeners = new Set<() => void>();
  private timer: unknown = null;
  private seq = 0;
  private appliedSeq = 0;
  private epoch = 0;
  private lastReadStartAt: number | null = null;
  private failures = 0;
  private busy = 0;
  private readInFlight = false;
  private polling = false;
  private expectRemoval = false;

  constructor(private readonly deps: StatusDeps = realDeps) {}

  // --- subscription (useSyncExternalStore) ---------------------------------

  subscribe = (listener: () => void): (() => void) => {
    this.listeners.add(listener);
    return () => {
      this.listeners.delete(listener);
    };
  };

  getSnapshot = (): StatusSnapshot => this.snap;

  private set(patch: Partial<StatusSnapshot>): void {
    const next = { ...this.snap, ...patch };
    for (const k of Object.keys(patch) as (keyof StatusSnapshot)[]) {
      if (next[k] !== this.snap[k]) {
        this.snap = next;
        for (const l of [...this.listeners]) l();
        return;
      }
    }
  }

  // --- lifecycle ------------------------------------------------------------

  /**
   * Binds the store to a key. A different key drops everything of the old one
   * (the previous team's reading is never shown for the new one) and reads at
   * once; the same key keeps its document and refreshes it.
   */
  attach(key: string | null): void {
    if (key !== this.snap.key) {
      this.clearTimer();
      this.epoch++;
      this.failures = 0;
      this.busy = 0;
      this.readInFlight = false;
      this.expectRemoval = false;
      this.appliedSeq = this.seq;
      this.lastReadStartAt = null;
      this.snap = { ...EMPTY, key, phase: key ? "loading" : "idle" };
      for (const l of [...this.listeners]) l();
    }
    if (key) void this.read();
  }

  /** Turns the page's polling on or off; the chip and badges only read once. */
  setPolling(on: boolean): void {
    this.polling = on;
    if (on) this.schedule();
    else this.clearTimer();
  }

  /** The tab became visible or hidden. */
  visibilityChanged(): void {
    if (this.deps.isHidden()) {
      this.clearTimer();
      return;
    }
    if (!this.polling || !this.canPoll()) return;
    this.clearTimer();
    const age = this.lastReadStartAt === null ? Infinity : this.deps.now() - this.lastReadStartAt;
    if (age >= POLL_MIN_GAP_MS) void this.read();
    else this.arm(POLL_MIN_GAP_MS - age);
  }

  /** Clears the "binding removed elsewhere" notice (the page moved on). */
  acknowledgeRemoval(): void {
    this.set({ removedElsewhere: false });
  }

  // --- reading --------------------------------------------------------------

  /** Reads R1 now (the first read, "Retry", the read after an unknowable outcome). */
  async read(): Promise<void> {
    const key = this.snap.key;
    if (!key) return;
    // One read at a time; a second caller is satisfied by the first.
    if (this.readInFlight) return;
    const epoch = this.epoch;
    const seq = ++this.seq;
    this.readInFlight = true;
    this.lastReadStartAt = this.deps.now();
    if (this.snap.phase === "error") this.set({ phase: "loading", failure: null });
    try {
      const doc = await this.deps.fetchState(key);
      if (epoch !== this.epoch) return;
      this.failures = 0;
      this.accept(doc, seq);
    } catch (e) {
      if (epoch !== this.epoch) return;
      this.readFailed(classifyWeeekFailure(e));
    } finally {
      if (epoch === this.epoch) {
        this.readInFlight = false;
        this.schedule();
      }
    }
  }

  private readFailed(failure: WeeekFailure): void {
    this.failures++;
    const haveDoc = this.snap.doc !== null;
    const forbidden = failure.kind === "http" && failure.status === 403;
    if (!haveDoc || forbidden) {
      // The first read failed, or the team is gone / the caller lost access.
      if (failure.kind === "unsupported" && !forbidden) {
        this.set({ phase: "unsupported", failure: null });
      } else {
        this.set({ phase: "error", failure });
      }
      return;
    }
    this.set({ stale: true });
  }

  private accept(doc: WeeekStateDocument, seq: number): void {
    if (seq <= this.appliedSeq) return; // a request started earlier than the shown one
    this.appliedSeq = seq;
    const prev = this.snap.doc;
    const patch: Partial<StatusSnapshot> = {
      phase: "ready",
      lastOkAt: this.deps.now(),
      stale: false,
      failure: null,
    };
    if (!sameDocument(prev, doc)) patch.doc = doc;
    if (doc.binding) {
      patch.removedElsewhere = false;
    } else if (prev?.binding && !this.expectRemoval) {
      patch.removedElsewhere = true;
    }
    if (!doc.binding) this.expectRemoval = false;
    this.set(patch);
  }

  // --- operator requests ----------------------------------------------------

  /**
   * Runs an operator request against the current key. While it runs, polling
   * waits. A returned document is shown unless a later-started request already
   * showed a newer one; a failure whose outcome cannot be known (no answer,
   * binding_not_found, binding_exists, 403) triggers an immediate read.
   */
  async operate<T extends WeeekStateDocument | void>(
    fn: (key: string) => Promise<T>,
    options: OperationOptions = {},
  ): Promise<OperationResult<T>> {
    const key = this.snap.key;
    if (!key) {
      return { ok: false, failure: { kind: "network", message: "no binding key" } };
    }
    const epoch = this.epoch;
    const seq = ++this.seq;
    this.busy++;
    this.clearTimer();
    if (options.removesBinding) this.expectRemoval = true;
    try {
      const value = await fn(key);
      if (epoch === this.epoch) {
        const doc = value as WeeekStateDocument | undefined;
        if (doc) this.accept(doc, seq);
        else if (options.removesBinding) void this.read();
      }
      return { ok: true, value };
    } catch (e) {
      const failure = classifyWeeekFailure(e);
      if (epoch === this.epoch) {
        if (options.removesBinding) this.expectRemoval = false;
        const reread =
          failure.kind === "network" ||
          (failure.kind === "http" &&
            (failure.status === 403 ||
              failure.code === "binding_not_found" ||
              failure.code === "binding_exists"));
        if (failure.kind === "http" && failure.status === 403) {
          this.set({ forbiddenOnWrite: true });
        }
        if (reread) void this.read();
      }
      return { ok: false, failure };
    } finally {
      if (epoch === this.epoch) {
        this.busy = Math.max(0, this.busy - 1);
        this.schedule();
      }
    }
  }

  // --- polling --------------------------------------------------------------

  private canPoll(): boolean {
    return (
      this.snap.key !== null &&
      (this.snap.phase === "ready" || this.snap.phase === "loading") &&
      this.snap.doc !== null
    );
  }

  /** The delay before the next poll given the failures so far. */
  nextDelay(): number {
    if (this.failures === 0) return POLL_PERIOD_MS;
    return Math.min(POLL_PERIOD_MS * 2 ** this.failures, POLL_MAX_PERIOD_MS);
  }

  private schedule(): void {
    this.clearTimer();
    if (!this.polling || !this.canPoll() || this.busy > 0 || this.readInFlight) return;
    if (this.deps.isHidden()) return;
    const sinceStart =
      this.lastReadStartAt === null ? Infinity : this.deps.now() - this.lastReadStartAt;
    const floor = Math.max(0, POLL_MIN_GAP_MS - sinceStart);
    this.arm(Math.max(this.nextDelay(), floor));
  }

  private arm(ms: number): void {
    this.clearTimer();
    this.timer = this.deps.setTimer(() => {
      this.timer = null;
      if (this.busy > 0 || this.deps.isHidden()) return;
      void this.read();
    }, ms);
  }

  private clearTimer(): void {
    if (this.timer !== null) {
      this.deps.clearTimer(this.timer);
      this.timer = null;
    }
  }
}

/** The one store the page, the chip, the badges and the card section share. */
export const weeekStatus = new WeeekStatusStore();
