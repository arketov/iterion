// The WEEEK sync screen — a sub-page of the board at /board/weeek
// (spec/screens.md, "Место экрана в студии"). The page shell lives here: access
// by mode and role, the whole-page states P1–P6, the stale/removed/forbidden
// notices, and the invisible polite live region. The blocks sit under it, top
// to bottom: "Status", "Connection" (with the token), "Import", "Statuses",
// "Tags ↔ labels", "Comments", "Actions". There is NO sidebar entry: the
// board's sub-pages are not listed there; the board's "Manage" menu, the chip
// and the card section lead here.
//
// The screen reads and writes only the routes R1–R3 and R5–R12 and reads the
// native board's states and labels (never writes it); it stores nothing in the
// browser, the address or the history.

import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { Link } from "wouter";

import { enableWeeekBinding } from "@/api/weeek";
import { useHeaderSlot } from "@/components/shared/useHeaderSlot";
import { Button } from "@/components/ui/Button";
import { EmptyState } from "@/components/ui/EmptyState";
import { InlineBanner } from "@/components/ui/InlineBanner";
import { Spinner } from "@/components/ui/Spinner";
import { failureText } from "./errorText";
import { SettingsSection } from "./SettingsSection";
import { StatusBlock, readingText } from "./StatusBlock";
import { weeekStatus, type WeeekStatusStore } from "./statusStore";
import { TokenBlock } from "./TokenBlock";
import { t } from "./texts";
import { absoluteWhen } from "./weeekTime";
import { useWeeekAccess, useWeeekStatus } from "./useWeeekStatus";

export default function WeeekSyncView() {
  return <WeeekSyncScreen />;
}

export function WeeekSyncScreen({ store = weeekStatus }: { store?: WeeekStatusStore }) {
  const access = useWeeekAccess();
  const snapRaw = useWeeekStatus(access.key, { poll: true, store });
  // The reading of another key (the previous team) is never shown for this one.
  const snap = snapRaw.key === access.key ? snapRaw : null;

  const [replaceSignal, setReplaceSignal] = useState(0);
  const [resuming, setResuming] = useState(false);
  const [resumeError, setResumeError] = useState<string | null>(null);
  // The settings form talks to the rest of the page through these: a request of
  // its own blocks "Resume sync", and so do its unsaved edits.
  const [addressSignal, setAddressSignal] = useState(0);
  const [tokenFocusSignal, setTokenFocusSignal] = useState(0);
  const [settingsDirty, setSettingsDirty] = useState(false);
  const [settingsPending, setSettingsPending] = useState(false);

  // --- header slot: title on the left, team (cloud) or scope (local) on the right ---
  const left = useMemo(
    () => <span className="text-sm font-semibold text-fg-default">{t("page.title")}</span>,
    [],
  );
  const right = useMemo(
    () => (
      <span className="text-xs text-fg-muted">
        {access.cloud
          ? access.teamName
            ? t("page.team", { team: access.teamName })
            : null
          : t("page.localScope")}
      </span>
    ),
    [access.cloud, access.teamName],
  );
  useHeaderSlot({ left, right });

  // --- the live region: one announcement per change of the reading ---------------
  const reading = snap?.doc?.binding ? readingText(snap.doc.binding) : null;
  const previousReading = useRef<string | null>(null);
  const previousKey = useRef<string | null>(null);
  const [announcement, setAnnouncement] = useState("");
  useEffect(() => {
    if (previousKey.current !== access.key) {
      previousKey.current = access.key;
      previousReading.current = reading;
      setAnnouncement("");
      return;
    }
    if (reading !== null && previousReading.current !== null && reading !== previousReading.current) {
      setAnnouncement(t("status.changed", { state: reading }));
    }
    if (reading !== null || snap?.phase === "ready") previousReading.current = reading;
  }, [reading, access.key, snap?.phase]);

  const resume = useCallback(async () => {
    setResuming(true);
    setResumeError(null);
    const res = await store.operate((key) => enableWeeekBinding(key));
    setResuming(false);
    if (!res.ok) setResumeError(failureText(res.failure)?.text ?? null);
  }, [store]);
  const openReplace = useCallback(() => setReplaceSignal((n) => n + 1), []);
  const openAddress = useCallback(() => setAddressSignal((n) => n + 1), []);
  const focusToken = useCallback(() => setTokenFocusSignal((n) => n + 1), []);

  const canManage = access.canManage && !(snap?.forbiddenOnWrite ?? false);

  // --- page states -----------------------------------------------------------------
  let body: ReactNode;
  if (!access.known) {
    body = <Loading />;
  } else if (access.cloud && !access.key) {
    // P4: no active team.
    body = <EmptyState message={t("state.noTeam")} />;
  } else if (!snap || snap.phase === "idle" || snap.phase === "loading") {
    // P1
    body = <Loading />;
  } else if (snap.phase === "unsupported") {
    // P2: not polled; the way out is a reload.
    body = <EmptyState message={t("state.unsupported")} />;
  } else if (snap.phase === "error") {
    // P5: the first read failed (or the team is gone: 403).
    const text = snap.failure ? failureText(snap.failure) : null;
    body = (
      <div className="space-y-3">
        <InlineBanner tone="danger" layout="inline">
          {text?.text ?? t("error.network")}
        </InlineBanner>
        <Button variant="secondary" onClick={() => void store.read()}>
          {t("action.retry")}
        </Button>
      </div>
    );
  } else if (snap.doc) {
    // P6
    const doc = snap.doc;
    const viewerNoBinding = !doc.binding && !canManage;
    // The token sits inside the "Connection" block; a viewer of a team with no binding has no blocks.
    const embedded = !viewerNoBinding && !!access.key;
    const token = (
      <TokenBlock
        doc={doc}
        canManage={canManage}
        openSignal={replaceSignal}
        focusSignal={tokenFocusSignal}
        store={store}
        embedded={embedded}
      />
    );
    body = (
      <div className="space-y-4">
        {snap.forbiddenOnWrite && (
          <InlineBanner tone="danger" layout="inline">
            {t("error.forbidden")}
          </InlineBanner>
        )}
        {snap.stale && snap.lastOkAt !== null && (
          <InlineBanner tone="warning" layout="inline">
            {t("state.stale", { when: absoluteWhen(new Date(snap.lastOkAt).toISOString()) })}
          </InlineBanner>
        )}
        {snap.removedElsewhere && (
          <InlineBanner tone="warning" layout="inline">
            {t("state.removedElsewhere")}
          </InlineBanner>
        )}
        {viewerNoBinding && <EmptyState message={t("state.noBindingViewer")} />}
        {doc.binding && (
          <StatusBlock
            doc={doc}
            lastOkAt={snap.lastOkAt}
            canManage={canManage}
            onReplaceToken={openReplace}
            onChangeAddress={openAddress}
            onResume={resume}
            busy={resuming}
            otherBusy={settingsPending}
            resumeBlockedHint={settingsDirty ? t("action.enableNeedsSave") : null}
            actionError={
              resumeError ? (
                <InlineBanner tone="danger" layout="inline">
                  {resumeError}
                </InlineBanner>
              ) : null
            }
          />
        )}
        {!embedded && token}
        {access.key && (
          <SettingsSection
            // A team change drops the form, its edits and its lists.
            key={access.key}
            doc={doc}
            teamKey={access.key}
            canManage={canManage}
            store={store}
            token={embedded ? token : null}
            addressSignal={addressSignal}
            externalBusy={resuming}
            onDirtyChange={setSettingsDirty}
            onPendingChange={setSettingsPending}
            onFocusToken={focusToken}
          />
        )}
      </div>
    );
  }

  return (
    <div className="h-full overflow-auto p-4 text-label">
      <div className="mx-auto max-w-4xl space-y-4">
        <header className="space-y-2">
          <Link href="/board" className="text-micro text-fg-muted hover:text-fg-default hover:underline">
            {t("page.back")}
          </Link>
          <h1 className="text-headline font-semibold tracking-tight text-fg-default">{t("page.title")}</h1>
          <p className="max-w-3xl text-micro text-fg-muted">{t("page.lead")}</p>
          {access.cloud && access.key && (
            <p className="text-micro text-fg-muted">
              {t("page.githubNote")}{" "}
              <Link href="/integrations?tab=project-board" className="underline hover:text-fg-default">
                {t("page.githubLink")}
              </Link>
            </p>
          )}
        </header>
        {body}
        {/* Invisible, polite: announces a change of the reading once, never on every poll. */}
        <p className="sr-only" role="status" aria-live="polite" data-testid="weeek-live-region">
          {announcement}
        </p>
      </div>
    </div>
  );
}

function Loading() {
  return (
    <p className="flex items-center gap-2 text-fg-muted" role="status">
      <Spinner size="sm" /> {t("state.loading")}
    </p>
  );
}
