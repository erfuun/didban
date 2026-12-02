import { Button } from "@sakaniui/react";
import type { ReactNode } from "react";

/** A pressed/not-pressed filter button; the pressed state is also exposed to screen readers. */
export function ToggleChip({
  pressed,
  onClick,
  children,
}: {
  pressed: boolean;
  onClick: () => void;
  children: ReactNode;
}) {
  return (
    <Button
      size="sm"
      variant={pressed ? "primary" : "outline"}
      aria-pressed={pressed}
      onClick={onClick}
    >
      {children}
    </Button>
  );
}
