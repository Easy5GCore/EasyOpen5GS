import type { ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { api, unwrap } from "@/lib/api";
import { Callout, Spinner } from "@/components/ui";
import { Logo, ThemeToggle } from "@/components/layout/AppShell";
import { HAStatusView } from "@/components/ha/HAStatus";
import { standbyAddress } from "@/lib/ha";

/**
 * StandbyGate asks the node's role first (public endpoint). A node of a pair
 * that is not active shows the standby page instead of the app; a single node,
 * the active node and an older API (no endpoint) show the app. It keeps asking
 * so a node that becomes active moves on to the sign-in by itself.
 */
export function StandbyGate({ children }: { children: ReactNode }) {
  const q = useQuery({
    queryKey: ["ha-gate"],
    queryFn: async () => {
      const r = await api.GET("/ha/role");
      return r.response.ok ? (r.data ?? null) : null;
    },
    refetchInterval: 5_000,
    retry: false,
  });
  if (q.isLoading)
    return (
      <div className="grid h-full min-h-64 place-items-center">
        <Spinner />
      </div>
    );
  const r = q.data;
  if (r?.paired && r.role !== "active") return <StandbyPage node={r.node} role={r.role} peer={r.peer_management} />;
  return <>{children}</>;
}

function StandbyPage({ node, role, peer }: { node: string; role: string; peer: string }) {
  const status = useQuery({
    queryKey: ["ha-standby-status"],
    queryFn: () => unwrap(api.GET("/ha/status")),
    refetchInterval: 3_000,
  });
  const link = standbyAddress(peer, window.location.port);
  return (
    <div className="flex min-h-full flex-col items-center px-4 py-10">
      <div className="absolute top-3 right-3">
        <ThemeToggle />
      </div>
      <div className="mb-6 flex justify-center">
        <Logo large />
      </div>
      <main className="w-full max-w-4xl space-y-5">
        <div className="rounded-xl border border-line bg-surface p-6 shadow-sm">
          <h1 className="text-lg font-semibold">
            {role === "unknown" ? `Node ${node} is not active` : `Node ${node} is the ${role} node`}
          </h1>
          <p className="mt-1 text-sm text-fg-muted">
            This node holds a copy of the core's configuration and data and keeps its services stopped; sign in on the active node to manage the core.
          </p>
          {link && (
            <p className="mt-4 text-sm">
              Active node:{" "}
              <a className="mono text-accent hover:underline" href={link}>
                {link}
              </a>
            </p>
          )}
        </div>
        {status.data?.paired && <HAStatusView body={status.data} />}
        {status.error && <Callout tone="warn">The status could not be read; this node's HA controller may be starting.</Callout>}
      </main>
    </div>
  );
}
