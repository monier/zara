import { useEffect, useId, useRef } from "react";
import { strings } from "../strings";
import { Button } from "./Button";

interface ConfirmDialogProps {
  open: boolean;
  title: string;
  body: string;
  action: string;
  busy?: boolean;
  onConfirm: () => void;
  onCancel: () => void;
}

/**
 * A modal confirmation on the native `<dialog>`: the browser traps focus, Escape cancels, and focus
 * returns where it was. Cancel is focused first, so Enter never confirms by accident.
 */
export function ConfirmDialog({
  open,
  title,
  body,
  action,
  busy = false,
  onConfirm,
  onCancel,
}: ConfirmDialogProps) {
  const ref = useRef<HTMLDialogElement>(null);
  const titleId = useId();
  const bodyId = useId();

  useEffect(() => {
    const dialog = ref.current;
    if (!dialog) return;
    if (open && !dialog.open) dialog.showModal();
    if (!open && dialog.open) dialog.close();
  }, [open]);

  return (
    <dialog
      ref={ref}
      aria-labelledby={titleId}
      aria-describedby={bodyId}
      onCancel={(event) => {
        event.preventDefault();
        onCancel();
      }}
      className="m-auto w-[min(28rem,calc(100%-2rem))] rounded-xl border border-stone-200 bg-white p-5 text-stone-900 shadow-xl backdrop:bg-stone-950/40 dark:border-stone-700 dark:bg-stone-900 dark:text-stone-100"
    >
      {open && (
        <>
          <h2 id={titleId} className="mb-2 text-lg font-semibold">
            {title}
          </h2>
          <p id={bodyId} className="mb-5 text-sm text-stone-700 dark:text-stone-300">
            {body}
          </p>
          <div className="flex justify-end gap-2">
            <Button autoFocus onClick={onCancel} disabled={busy}>
              {strings.users.confirmCancel}
            </Button>
            <Button variant="danger" onClick={onConfirm} disabled={busy}>
              {action}
            </Button>
          </div>
        </>
      )}
    </dialog>
  );
}
