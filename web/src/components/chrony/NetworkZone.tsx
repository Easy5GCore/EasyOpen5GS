// The time zone phones show. The MME (4G) and AMF (5G) send the host's local
// zone to every phone that attaches, so the host zone is the network's zone.
// The host setting is the only store (PUT /system/host); these pieces ask for
// it in the setup wizard, hint at it in the Time panel, and offer the MME and
// AMF restart that makes phones pick a change up.
import { useState } from "react";
import { Link } from "@tanstack/react-router";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Clock } from "lucide-react";
import { api, unwrap } from "@/lib/api";
import { useCan } from "@/lib/auth";
import { browserZone, needsZoneAsk, prefillZone } from "@/lib/timezone";
import { Button, Callout, Card, CardHeader, ErrorBox, Input } from "@/components/ui";
import { RestartMobility } from "@/components/subscribers/RestartMobility";

/** PHONES_ZONE_AFTER: what the restart does for phones. */
export const PHONES_ZONE_AFTER = ", with the new time zone";

/** PhonesZoneRestart: the confirmed one-click restart after a zone change. */
export function PhonesZoneRestart({ zone, className }: { zone: string; className?: string }) {
  return (
    <RestartMobility
      className={className}
      reason={`Network time zone set to ${zone}`}
      title="Restart the MME and AMF so phones get the new time zone"
      after={PHONES_ZONE_AFTER}
      intro={
        <>
          Phones take their clock's time zone from the network. The MME (4G) and the AMF (5G) read this host's time zone only when they start, so
          phones keep showing the old zone until they restart. Restarting drops every phone on the network for a few seconds; each picks up the new
          zone when it reconnects (airplane mode on and off does not help before the restart).
        </>
      }
    />
  );
}

/** NetworkTimeZoneCard: the wizard's question while the host is on UTC. */
export function NetworkTimeZoneCard({ coreDeployed }: { coreDeployed: boolean }) {
  const can = useCan();
  const qc = useQueryClient();
  const time = useQuery({
    queryKey: ["host-time"],
    queryFn: () => unwrap(api.GET("/system/time")),
    enabled: can("system.read"),
  });
  const zones = useQuery({
    queryKey: ["timezones"],
    queryFn: () => unwrap(api.GET("/system/timezones")),
    staleTime: Infinity,
    enabled: can("system.read"),
  });
  const [pick, setPick] = useState<string>();
  const [saved, setSaved] = useState<string>();
  const [needRestart, setNeedRestart] = useState(false);
  const save = useMutation({
    mutationFn: (timezone: string) => unwrap(api.PUT("/system/host", { body: { timezone } })),
    onSuccess: (d, timezone) => {
      qc.setQueryData(["host-time"], d);
      setSaved(timezone);
      setNeedRestart(d.mobility_restart_needed);
    },
  });
  const host = time.data?.state.timezone;
  // Shown while the host is on UTC, and after the owner just changed it here (so the answer stays visible).
  if (!saved && !needsZoneAsk(host)) return null;
  const value = pick ?? prefillZone(browserZone(), zones.data);
  const known = !zones.data || zones.data.includes(value);
  return (
    <Card>
      <CardHeader
        title="Network time zone"
        description="Phones set their clock and time zone from the network. They get the zone this host is set to, which is UTC until you change it."
      />
      <div className="space-y-3 p-4">
        {saved ? (
          <Callout tone="ok" title={`Time zone set to ${saved}`}>
            <p>
              Phones show {saved} local time.{" "}
              {coreDeployed
                ? "The network functions read the zone when they start, see below."
                : "The core is not deployed yet: the MME and AMF read this zone when they start at the first deployment."}
            </p>
          </Callout>
        ) : (
          <>
            <p className="text-[13px] text-fg-muted">
              A phone shows the right local time only if the network sends it the right zone. This host is on UTC, so every phone on this network would
              show UTC. Choose the zone where the phones are; it is the host's time zone (also under Chrony, Time), and nothing else changes: logs and
              configurations stay in UTC.
            </p>
            <div className="flex flex-wrap items-end gap-2">
              <div className="min-w-64 flex-1">
                <label htmlFor="network-tz" className="mb-1 block text-xs font-medium text-fg-muted">
                  Time zone (prefilled from this browser)
                </label>
                <Input
                  id="network-tz"
                  list="network-tz-list"
                  value={value}
                  placeholder="Search: America/Chicago, Europe/Paris…"
                  onChange={(e) => setPick(e.target.value)}
                  aria-invalid={!known || undefined}
                  disabled={!can("system.write")}
                />
                <datalist id="network-tz-list">
                  {(zones.data ?? []).map((z) => (
                    <option key={z} value={z} />
                  ))}
                </datalist>
              </div>
              <Button
                variant="primary"
                disabled={!can("system.write") || !value || !known}
                loading={save.isPending}
                onClick={() => save.mutate(value)}
              >
                <Clock className="size-3.5" /> Use this time zone
              </Button>
            </div>
            {!known && <p className="text-[12px] text-err">This host does not know that zone: pick one from the list.</p>}
            {!can("system.write") && <p className="text-[12px] text-fg-muted">Changing it needs the system.write permission: ask an administrator.</p>}
            <p className="text-[12px] text-fg-subtle">
              You can skip this and set it later under{" "}
              <Link to="/config/$component" params={{ component: "chrony" }} className="text-accent hover:underline">
                Chrony, Time
              </Link>
              .
            </p>
            <ErrorBox error={save.error} />
          </>
        )}
        {saved && needRestart && coreDeployed && <PhonesZoneRestart zone={saved} />}
      </div>
    </Card>
  );
}

/** UtcHint: the Time panel's non-blocking advice (see utcHint in lib/timezone). */
export function PhonesUtcHint({ text, onSet, canSet }: { text: string; onSet: () => void; canSet: boolean }) {
  return (
    <Callout tone="warn" title="Phones will show UTC">
      <p>
        {text} The MME and AMF send this host's time zone to every phone that attaches.
      </p>
      {canSet && (
        <Button size="sm" variant="outline" className="mt-2" onClick={onSet}>
          Set the network time zone
        </Button>
      )}
    </Callout>
  );
}
