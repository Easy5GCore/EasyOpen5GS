// Stale component drafts (components/config/StaleDraft).
//
// A component draft records the live file it was made against. When the
// live file changes under it (a core deployment renders it again, a
// rollback, an edit in a terminal), applying the draft would quietly revert
// that change: the draft is stale. The component page offers Discard or
// Rebase (the draft's edits merged onto the new live file); the core review
// lists the open drafts and which of them its deployment makes stale.

/** One file's rebase outcome (RebaseResult.files[]). */
export interface RebasedFile {
  rel: string;
  result: string;
  conflicts?: string[] | null;
}

/** rebaseMessage summarises a rebase for a toast: ok, and the text. */
export function rebaseMessage(r: { applied: boolean; files?: RebasedFile[] | null }): { ok: boolean; text: string } {
  const files = r.files ?? [];
  if (r.applied) {
    const rebased = files.filter((f) => f.result === "rebased").map((f) => f.rel);
    const dropped = files.filter((f) => f.result === "dropped").map((f) => f.rel);
    const parts: string[] = [];
    if (rebased.length) parts.push(`${rebased.join(", ")}: your edits now sit on the current live file`);
    if (dropped.length) parts.push(`${dropped.join(", ")}: the live file already has your edits, so the draft of it was dropped`);
    return { ok: true, text: parts.join("; ") || "The draft was already up to date" };
  }
  const why = files
    .filter((f) => f.result === "conflict" || f.result === "no_base")
    .map((f) =>
      f.result === "no_base"
        ? `${f.rel}: the version the draft was made from is no longer in the history`
        : `${f.rel}: your draft and the new live file changed the same lines (${(f.conflicts ?? []).join("; ")})`,
    );
  return { ok: false, text: `Nothing was changed. ${why.join(". ")}. Edit the draft in Advanced mode, or discard it.` };
}

/** One open draft as the core review lists it (Preview.component_drafts[]). */
export interface CoreDraftNote {
  component: string;
  title: string;
  files?: string[] | null;
  stale?: string[] | null;
  touched?: string[] | null;
}

const base = (p: string) => p.slice(p.lastIndexOf("/") + 1);

/** draftWarnings: one line per open component draft, most serious first. */
export function draftWarnings(drafts: CoreDraftNote[] | null | undefined): { component: string; title: string; tone: "warn" | "info"; text: string }[] {
  const out = (drafts ?? []).map((d) => {
    const touched = (d.touched ?? []).map(base);
    const stale = (d.stale ?? []).filter((p) => !(d.touched ?? []).includes(p)).map(base);
    const files = (d.files ?? []).map(base);
    if (touched.length) {
      return {
        component: d.component,
        title: d.title,
        tone: "warn" as const,
        text: `This deployment rewrites ${touched.join(", ")}, which has an unapplied draft. The draft becomes stale: applying it unrebased would undo this deployment's change. Rebase or discard it on the ${d.title} page afterwards.`,
      };
    }
    if (stale.length) {
      return {
        component: d.component,
        title: d.title,
        tone: "warn" as const,
        text: `The draft of ${stale.join(", ")} is already stale (the live file changed since it was made). Rebase or discard it on the ${d.title} page.`,
      };
    }
    return {
      component: d.component,
      title: d.title,
      tone: "info" as const,
      text: `Unapplied draft of ${files.join(", ")}; this deployment doesn't touch it.`,
    };
  });
  return out.sort((a, b) => (a.tone === b.tone ? a.title.localeCompare(b.title) : a.tone === "warn" ? -1 : 1));
}
