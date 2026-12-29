// The "Managed by EasyManager" surfaces: the shell's badge, the banner on an
// owned page with Open EasyManager, and the fence that turns the page's
// controls off for a session that is not EasyManager's.
import { useEffect, useRef, type ReactNode } from "react";
import { Link, useRouterState } from "@tanstack/react-router";
import { ExternalLink, Router } from "lucide-react";
import { Badge, Button, Callout, Tip } from "@/components/ui";
import { SectionBannerContext, useSectionBannerSlot } from "@/components/layout/SectionLayout";
import { FENCE_KEEPS, areaOfPath, managedBy, managerURL, OWNED_AREA_TERMS } from "@/lib/owner";
import { useOwner, useOwnedNote } from "./useOwner";

/** ManagedBadge is the shell's note while an EasyManager owns the core. */
export function ManagedBadge() {
  const st = useOwner().data;
  const note = managedBy(st);
  if (!note) return null;
  return (
    <Tip content={`${note}. It alone changes the owned pages; see Administration → Owner.`}>
      <Link to="/owner" className="hidden min-w-0 md:inline-flex">
        <Badge tone="accent" className="truncate">
          <Router className="size-3" aria-hidden /> {note}
        </Badge>
      </Link>
    </Tip>
  );
}

/** OpenManagerButton opens EasyManager's web UI (the owner record's URL). */
export function OpenManagerButton({ className }: { className?: string }) {
  const url = managerURL(useOwner().data);
  if (!url) return null;
  return (
    <a href={url} target="_blank" rel="noreferrer" data-owned-allow className={className}>
      <Button size="sm" variant="outline" data-owned-allow>
        <ExternalLink className="size-3.5" /> Open EasyManager
      </Button>
    </a>
  );
}

/** ManagedBanner is the note at the top of an owned page. */
export function ManagedBanner({ path }: { path: string }) {
  const note = useOwnedNote(path);
  const area = areaOfPath(path);
  if (!note || !area) return null;
  return (
    <div className="mx-auto max-w-[1440px] px-4 pt-4 sm:px-6 lg:px-8" data-owned-allow>
      <Callout tone="info" title={note}>
        <div className="flex flex-wrap items-center justify-between gap-2">
          <span>
            {OWNED_AREA_TERMS[area].help} This page is read-only here. To change it on this core directly, release the ownership under{" "}
            <Link to="/owner" className="text-accent hover:underline">
              Administration → Owner
            </Link>
            .
          </span>
          <OpenManagerButton />
        </div>
      </Callout>
    </div>
  );
}

const OFF = "data-owned-off";

function fence(root: HTMLElement) {
  root.querySelectorAll<HTMLElement>("input, select, textarea, button").forEach((el) => {
    if (el.hasAttribute(OFF) || el.matches(FENCE_KEEPS) || el.closest(FENCE_KEEPS) || el.closest("[role=tablist]")) return;
    if ((el as HTMLButtonElement).disabled) return;
    el.setAttribute(OFF, "");
    (el as HTMLButtonElement).disabled = true;
  });
}

function unfence(root: HTMLElement) {
  root.querySelectorAll<HTMLElement>(`[${OFF}]`).forEach((el) => {
    el.removeAttribute(OFF);
    (el as HTMLButtonElement).disabled = false;
  });
}

/** OwnedFence wraps a page: on an owned page, for a session that is not the owner's, it shows the banner and
 * disables every input and button but the tabs and the disclosure toggles (the server answers 409 anyway). */
export function OwnedFence({ children }: { children: ReactNode }) {
  const path = useRouterState({ select: (s) => s.location.pathname });
  const note = useOwnedNote(path);
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const root = ref.current;
    if (!root) return;
    if (!note) {
      unfence(root);
      return;
    }
    fence(root);
    const mo = new MutationObserver(() => fence(root));
    mo.observe(root, { childList: true, subtree: true, attributes: true, attributeFilter: ["disabled"] });
    return () => mo.disconnect();
  }, [note, path]);
  // A page with a section navbar shows the banner at the top of its right column, so the navbar runs the full height.
  const slot = useSectionBannerSlot(<ManagedBanner path={path} />);
  return (
    <SectionBannerContext.Provider value={slot.value}>
      {slot.shellShows && slot.value.node}
      <div ref={ref} className="min-h-0 flex-1">{children}</div>
    </SectionBannerContext.Provider>
  );
}
