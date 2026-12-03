import { Button } from "@sakaniui/react";
import { type ReactNode, useEffect, useRef } from "react";

/**
 * A modal that asks before something with side effects runs. It is the
 * browser's own <dialog>, so focus stays inside it and Escape closes it.
 * Focus starts on Cancel: Enter alone never runs the action.
 */
export function ConfirmDialog({
  open,
  title,
  children,
  confirmLabel,
  cancelLabel,
  busy,
  error,
  onConfirm,
  onCancel,
}: {
  open: boolean;
  title: string;
  children: ReactNode;
  confirmLabel: string;
  cancelLabel: string;
  busy: boolean;
  error?: string;
  onConfirm: () => void;
  onCancel: () => void;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    const d = ref.current;
    if (!d) return;
    if (open && !d.open) d.showModal();
    if (!open && d.open) d.close();
  }, [open]);
  return (
    <dialog
      ref={ref}
      className="confirm-dialog"
      aria-labelledby="confirm-title"
      // Escape fires "cancel"; keep React state in step with the element.
      onCancel={(e) => {
        e.preventDefault();
        if (!busy) onCancel();
      }}
    >
      {open && (
        <div className="confirm-body">
          <h2 id="confirm-title">{title}</h2>
          {children}
          {error && (
            <p role="alert" className="form-error">
              {error}
            </p>
          )}
          <div className="form-actions">
            <Button
              type="button"
              variant="outline"
              autoFocus
              disabled={busy}
              onClick={onCancel}
            >
              {cancelLabel}
            </Button>
            <Button type="button" disabled={busy} onClick={onConfirm}>
              {confirmLabel}
            </Button>
          </div>
        </div>
      )}
    </dialog>
  );
}
