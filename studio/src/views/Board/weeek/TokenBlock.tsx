// The "Token" part of the WEEEK sync screen (spec/screens.md, "Токен"): it sits
// inside the "Connection" block, or alone for a viewer of a team with no binding.
//
// The token lives ONLY in the state of the password field while the operator
// types it. After ANY answer — success, a form refusal, a WEEEK refusal, a
// failure — the field is cleared. The value goes into the body of R2 and
// nowhere else: not into a query cache, the studio's log, the browser's
// storage, the address or the history. The field has no name a browser could
// offer to save or fill, no "show" button, no copy; the value is never trimmed
// or altered (the server checks the form and answers with a rule and a
// position, never with the value).

import { useEffect, useId, useRef, useState } from "react";

import { deleteWeeekBinding, putWeeekToken, type WeeekStateDocument } from "@/api/weeek";
import { Button } from "@/components/ui/Button";
import { Card } from "@/components/ui/Card";
import { InlineBanner } from "@/components/ui/InlineBanner";
import { Input } from "@/components/ui/Input";
import { Spinner } from "@/components/ui/Spinner";
import { useConfirm } from "@/hooks/useConfirm";
import { failureText, type FailureText } from "./errorText";
import { weeekStatus, type WeeekStatusStore } from "./statusStore";
import { t } from "./texts";

export interface TokenBlockProps {
  doc: WeeekStateDocument;
  canManage: boolean;
  /** Raise the counter to open the replace field (the suspension banner's button). */
  openSignal?: number;
  /** Raise the counter to give the block focus (a request refused with token_not_set). */
  focusSignal?: number;
  store?: WeeekStatusStore;
  /** Inside the "Connection" block: a section of it rather than a card of its own. */
  embedded?: boolean;
}

type Outcome = { kind: "saved" } | { kind: "resumed" } | { kind: "error"; failure: FailureText } | null;

export function TokenBlock({
  doc,
  canManage,
  openSignal = 0,
  focusSignal = 0,
  store = weeekStatus,
  embedded = false,
}: TokenBlockProps) {
  const ids = useId();
  const warningId = `${ids}-warning`;
  const errorId = `${ids}-error`;
  const inputRef = useRef<HTMLInputElement>(null);
  const regionRef = useRef<HTMLDivElement>(null);
  const docRef = useRef(doc);
  docRef.current = doc;

  // The token: component state only, never mirrored anywhere else.
  const [value, setValue] = useState("");
  const [busy, setBusy] = useState(false);
  const [expanded, setExpanded] = useState(false);
  const [outcome, setOutcome] = useState<Outcome>(null);
  const [removeError, setRemoveError] = useState<FailureText | null>(null);
  const { confirm, dialog } = useConfirm();

  const tokenSet = doc.token_set;
  const hasBinding = doc.binding !== null;
  // "token set" shows the indicator; the field is hidden until "Replace token…".
  const fieldVisible = canManage && (tokenSet !== true || expanded);

  // The suspension banner's "Replace token…" opens the field and focuses it.
  const lastSignal = useRef(openSignal);
  useEffect(() => {
    if (openSignal === lastSignal.current) return;
    lastSignal.current = openSignal;
    setExpanded(true);
  }, [openSignal]);
  useEffect(() => {
    if (expanded) inputRef.current?.focus();
  }, [expanded]);

  // A refusal with token_not_set elsewhere on the page: this block gets focus
  // (the field when it is shown, else the block itself).
  const lastFocusSignal = useRef(focusSignal);
  useEffect(() => {
    if (focusSignal === lastFocusSignal.current) return;
    lastFocusSignal.current = focusSignal;
    if (inputRef.current) inputRef.current.focus();
    else regionRef.current?.focus();
  }, [focusSignal]);

  async function submit() {
    if (busy || value === "") return;
    const previous = docRef.current;
    setBusy(true);
    setOutcome(null);
    // The value leaves component state the moment it is handed to the request.
    const sent = value;
    const res = await store.operate((key) => putWeeekToken(key, sent));
    // After ANY answer the field is empty again.
    setValue("");
    setBusy(false);
    if (res.ok) {
      const next = res.value;
      const lifted =
        previous.binding?.suspended?.reason === "token" && next?.binding?.health === "waiting";
      setExpanded(false);
      setOutcome({ kind: lifted ? "resumed" : "saved" });
      return;
    }
    const text = failureText(res.failure);
    if (text) setOutcome({ kind: "error", failure: text });
  }

  async function removeToken() {
    const ok = await confirm({
      title: t("dialog.deleteToken.title"),
      message: t("dialog.deleteToken"),
      confirmLabel: t("dialog.deleteToken.confirm"),
      confirmVariant: "danger",
    });
    if (!ok) return;
    setRemoveError(null);
    const res = await store.operate((key) => deleteWeeekBinding(key), { removesBinding: true });
    if (!res.ok) {
      const text = failureText(res.failure);
      if (text) setRemoveError(text);
    } else {
      setOutcome(null);
    }
  }

  const indicator =
    tokenSet === true ? t("token.set") : tokenSet === false ? t("token.notSet") : t("token.unknown");

  const errorText = outcome?.kind === "error" ? outcome.failure : null;

  const Heading = embedded ? "h3" : "h2";

  return (
    <Card
      ref={regionRef}
      tabIndex={-1}
      role="region"
      aria-labelledby={`${ids}-heading`}
      flush={embedded}
      className={`space-y-3 text-label outline-none ${embedded ? "border-0 bg-transparent shadow-none" : ""}`}
    >
      <Heading
        id={`${ids}-heading`}
        className={embedded ? "text-micro font-medium text-fg-default" : "text-sm font-semibold text-fg-default"}
      >
        {t("token.heading")}
      </Heading>

      <p data-testid="weeek-token-indicator">{indicator}</p>

      {outcome?.kind === "saved" && (
        <InlineBanner tone="success" layout="inline">
          {t("token.saved")}
        </InlineBanner>
      )}
      {outcome?.kind === "resumed" && (
        <InlineBanner tone="success" layout="inline">
          {t("token.savedResumed")}
        </InlineBanner>
      )}

      {fieldVisible && (
        <form
          className="space-y-2"
          autoComplete="off"
          onSubmit={(e) => {
            e.preventDefault();
            void submit();
          }}
        >
          {/* Read before typing, tied to the field as its description; it cannot be dismissed. */}
          <p id={warningId} className="text-micro text-fg-muted" data-testid="weeek-token-warning">
            {t("token.warning")}
          </p>
          <label htmlFor={`${ids}-field`} className="block text-micro font-medium text-fg-default">
            {t("token.field")}
          </label>
          <Input
            id={`${ids}-field`}
            ref={inputRef}
            type="password"
            size="md"
            // No `name`: nothing for a browser to offer to save or fill.
            autoComplete="off"
            autoCapitalize="off"
            autoCorrect="off"
            spellCheck={false}
            data-lpignore="true"
            data-1p-ignore="true"
            value={value}
            onChange={(e) => setValue(e.target.value)}
            disabled={busy}
            error={errorText !== null}
            aria-describedby={errorText ? `${warningId} ${errorId}` : warningId}
          />
          {errorText && (
            <div id={errorId}>
              <InlineBanner tone="danger" layout="inline">
                <p>{errorText.text}</p>
              </InlineBanner>
            </div>
          )}
          {busy && (
            <p className="flex items-center gap-2 text-micro text-fg-muted" role="status">
              <Spinner size="xs" /> {t("token.checking")}
            </p>
          )}
          <Button type="submit" size="md" variant="primary" loading={busy} disabled={busy || value === ""}>
            {t("token.check")}
          </Button>
        </form>
      )}

      {canManage && tokenSet === true && !expanded && (
        <div className="flex flex-wrap items-center gap-2">
          <Button size="md" variant="secondary" onClick={() => setExpanded(true)}>
            {t("token.replace")}
          </Button>
          {!hasBinding && (
            <Button size="md" variant="ghost" onClick={() => void removeToken()}>
              {t("action.deleteToken")}
            </Button>
          )}
        </div>
      )}
      {removeError && (
        <InlineBanner tone="danger" layout="inline">
          {removeError.text}
        </InlineBanner>
      )}
      {dialog}
    </Card>
  );
}
