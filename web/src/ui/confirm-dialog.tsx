import { type ReactNode, useId, useRef, useState } from "react";
import { errorMessage } from "@/data/api";
import { t } from "@/lib/i18n";
import { Button } from "@/ui/button";
import { Dialog } from "@/ui/dialog";
import { FormAlert } from "@/ui/form";

interface ConfirmProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  title: string;
  /** What will happen, in a sentence or two. */
  body?: ReactNode;
  /** The word on the button that does it: "Remove", "Revoke". */
  confirm: string;
  /** The word on the button that does not: "Cancel" when left out. */
  cancel?: string;
  /** Not destructive: the button is the ordinary blue one. */
  safe?: boolean;
  /** Does it. The dialog closes when this resolves and shows the message when it throws. */
  onConfirm: () => Promise<unknown> | void;
  /** What takes the cursor back when it closes, where what opened it is gone (removed with what it removed). */
  finalFocus?: () => HTMLElement | null | undefined;
  children?: ReactNode;
}

/** Asks before something that cannot be undone, and shows the server's refusal if it says no. */
export function ConfirmDialog({
  open,
  onOpenChange,
  title,
  body,
  confirm,
  cancel: cancelWord,
  safe,
  onConfirm,
  finalFocus,
  children,
}: ConfirmProps) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const bodyId = useId();
  const cancel = useRef<HTMLButtonElement>(null);

  const change = (next: boolean) => {
    // Not closed while it does what it asked: what it does would go on unseen, its outcome lost.
    if (!next && busy) return;
    if (!next) setError("");
    onOpenChange(next);
  };

  async function run() {
    setBusy(true);
    setError("");
    try {
      await onConfirm();
      change(false);
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Dialog
      open={open}
      onOpenChange={change}
      title={title}
      size="sm"
      // What it warns of is read with its title, and the cursor starts on Cancel: Enter does not do it unread.
      describedBy={body ? bodyId : undefined}
      initialFocus={() => cancel.current}
      finalFocus={finalFocus}
      footer={
        <>
          <Button ref={cancel} disabled={busy} onClick={() => change(false)}>
            {cancelWord ?? t("common.cancel")}
          </Button>
          <Button variant={safe ? "primary" : "danger"} disabled={busy} onClick={() => void run()}>
            {confirm}
          </Button>
        </>
      }
    >
      <div className="flex flex-col gap-3">
        {body && (
          <div id={bodyId} className="text-sm text-ink-2">
            {body}
          </div>
        )}
        {children}
        <FormAlert>{error}</FormAlert>
      </div>
    </Dialog>
  );
}
