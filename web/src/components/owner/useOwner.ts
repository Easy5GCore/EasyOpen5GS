// GET /owner as a shared query: the shell's "Managed by" note, the banner,
// the read-only fence and the Owner page read it.
import { api, unwrap } from "@/lib/api";
import { useLiveQuery } from "@/lib/live";
import { useMe } from "@/lib/auth";
import { ownedNote } from "@/lib/owner";

export const ownerKey = ["owner"] as const;

/** useOwner is GET /owner for any signed-in user (live: status:owner). */
export function useOwner() {
  const { data: me } = useMe();
  return useLiveQuery({
    topic: "status:owner",
    queryKey: ownerKey,
    queryFn: () => unwrap(api.GET("/owner")),
    enabled: !!me && !me.mfa_setup_required,
    retry: false,
  });
}

/** useOwnedNote is why the controls of this page are off ("": they are not). */
export function useOwnedNote(path: string): string {
  const { data: me } = useMe();
  return ownedNote(useOwner().data, path, !!me?.via_owner);
}
