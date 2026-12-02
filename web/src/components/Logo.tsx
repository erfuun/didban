import { IconEye } from "@sakaniui/react/icons";

/** The Didban mark: an eye on a brand-coloured tile. */
export function Logo({ size = 28 }: { size?: number }) {
  return (
    <span className="logo" data-size={size}>
      <IconEye size={Math.round(size * 0.62)} />
    </span>
  );
}
