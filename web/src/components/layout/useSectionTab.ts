// The section a page shows (?tab=, the default section has none) and how to move to another one. Steps of the page's
// own flow (Review, Deploy: `flows`) are not in the URL: they live in the page until a URL section is picked.
import { useNavigate, useSearch } from "@tanstack/react-router";
import { useCallback, useState } from "react";
import { pickSection, type SectionItem } from "@/lib/sectionnav";

export function useSectionTab<T extends string>(route: string, items: SectionItem<T>[], fallback: T, flows: readonly T[] = []): readonly [T, (id: T) => void] {
  const search = useSearch({ strict: false }) as { tab?: string };
  const navigate = useNavigate();
  const [flow, setFlow] = useState<T | undefined>();
  const urlItems = items.filter((i) => !flows.includes(i.id));
  const fromUrl = pickSection(urlItems, search.tab, fallback) ?? fallback;
  const flowShown = flow !== undefined && items.some((i) => i.id === flow && !i.hidden);
  const tab = flowShown ? (flow as T) : fromUrl;
  const select = useCallback(
    (id: T) => {
      if (flows.includes(id)) {
        setFlow(id);
        return;
      }
      setFlow(undefined);
      void navigate({
        to: route,
        search: (prev: Record<string, unknown>) => {
          const next = { ...prev };
          if (id === fallback) delete next.tab;
          else next.tab = id;
          return next;
        },
        replace: true,
      } as never);
    },
    // flows is a constant list of the page
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [navigate, route, fallback],
  );
  return [tab, select] as const;
}
