// GET /owner as a shared query: the shell's "Managed by" note, the banner,
// the read-only fence and the Owner page read it.
import { useQuery } from "@tanstack/react-query";
import { api, unwrap } from "@/lib/api";
import { useMe } from "@/lib/auth";
import { ownedNote, type OwnerStatus } from "@/lib/owner";

export const ownerKey = ["owner"] as const;

/** useOwner is GET /owner for any signed-in user (every 30 s; every 5 s while a code waits). */
export function useOwner() {
  const { data: me } = useMe();
  return useQuery({
    queryKey: ownerKey,
    queryFn: () => unwrap(api.GET("/owner")),
    enabled: !!me && !me.mfa_setup_required,
    refetchInterval: (q) => {
      const st = q.state.data as OwnerStatus | undefined;
      return st?.code?.state === "waiting" || st?.code?.state === "contacted" ? 5_000 : 30_000;
    },
    retry: false,
  });
}

/** useOwnedNote is why the controls of this page are off ("": they are not). */
export function useOwnedNote(path: string): string {
  const { data: me } = useMe();
  return ownedNote(useOwner().data, path, !!me?.via_owner);
}
