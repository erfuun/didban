import { copy } from "../copy";

/** Stands in for a page that a later task builds. */
export function Placeholder({ title }: { title: string }) {
  return (
    <section>
      <h1>{title}</h1>
      <p className="muted">{copy.placeholder.comingSoon}</p>
    </section>
  );
}
