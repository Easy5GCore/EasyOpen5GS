// The Chrony page's "Status" view: what chronyc reports, refreshed every 5
// seconds. tracking (the clock against its reference), sources and their
// statistics, the NTP clients (the base stations asking this host for the
// time) and the server's counters.
import { useQuery } from "@tanstack/react-query";
import { api, unwrap, type Schemas } from "@/lib/api";
import { pollSeconds } from "@/lib/chrony";
import { Badge, Callout, Card, CardHeader, ErrorBox, Spinner, Table, Td, Th, Tip } from "@/components/ui";
import { fmtAgo, fmtOffset, sourceState } from "@/components/chrony/TimePanel";

type Status = Schemas["ChronyStatus"];

function KV({ label, tip, children }: { label: string; tip: string; children: React.ReactNode }) {
  return (
    <div className="min-w-0">
      <Tip content={tip}>
        <dt className="label-caps cursor-help">{label}</dt>
      </Tip>
      <dd className="mono mt-0.5 truncate text-[13px] text-fg">{children}</dd>
    </div>
  );
}

function fmtInterval(log2?: number | null) {
  const s = pollSeconds(log2);
  if (s === undefined) return "—";
  return s < 1 ? `${s} s` : s < 120 ? `${s} s` : s < 7200 ? `${Math.round(s / 60)} min` : `${Math.round(s / 3600)} h`;
}

/** ntpService says whether the plan's NTP address is served. */
export function ChronyStatusPanel({ ntpAddress }: { ntpAddress?: string }) {
  const q = useQuery({
    queryKey: ["chrony-status"],
    queryFn: () => unwrap(api.GET("/chrony/status")),
    refetchInterval: 5_000,
  });
  if (q.isLoading) {
    return (
      <div className="grid h-64 place-items-center">
        <Spinner />
      </div>
    );
  }
  if (q.error) return <ErrorBox error={q.error} className="m-5" />;
  const st = q.data as Status;
  const t = st.tracking;
  const clients = [...(st.clients ?? [])].sort((a, b) => (a.last_ntp ?? 1e12) - (b.last_ntp ?? 1e12));
  const ss = st.serverstats;
  return (
    <div className="min-h-0 flex-1 overflow-y-auto">
      <div className="mx-auto max-w-6xl space-y-4 p-5">
        {!st.active && (
          <Callout tone="err" title="chrony isn't running">
            Nothing below is current: start chrony from the Services page, or apply a configuration that chronyd accepts.
          </Callout>
        )}
        <Card>
          <CardHeader
            title="Tracking"
            description="The host clock against the source chrony follows (chronyc tracking)."
            actions={
              ntpAddress ? (
                <Tip content="The core plan's NTP service address: the base stations ask this host for the time there.">
                  <span className="cursor-help">
                    <Badge tone="accent">serving NTP at {ntpAddress}</Badge>
                  </span>
                </Tip>
              ) : undefined
            }
          />
          {t ? (
            <dl className="grid grid-cols-2 gap-x-6 gap-y-3 p-4 sm:grid-cols-4">
              <KV label="Reference" tip="The source chrony follows (its reference ID and name).">
                {t.reference || t.ref_id || "—"}
              </KV>
              <KV label="Stratum" tip="Distance from a reference clock: the source's stratum plus one. Base stations served by this host see this value.">
                {t.stratum}
              </KV>
              <KV label="Offset" tip="How far the host clock is from the source right now (positive: the host is fast).">
                {fmtOffset(t.offset)}
              </KV>
              <KV label="RMS offset" tip="The long-term average of the offset.">
                {fmtOffset(t.rms_offset)}
              </KV>
              <KV label="Frequency" tip="How fast the host clock would drift without correction, in ppm (parts per million).">
                {t.frequency?.toFixed(3)} ppm
              </KV>
              <KV label="Skew" tip="The error bound of the frequency estimate, in ppm.">
                {t.skew?.toFixed(3)} ppm
              </KV>
              <KV label="Root delay" tip="The round trip to the stratum-1 reference over the whole chain.">
                {fmtOffset(t.root_delay)}
              </KV>
              <KV label="Root dispersion" tip="The accumulated error over the whole chain.">
                {fmtOffset(t.root_dispersion)}
              </KV>
              <KV label="Update interval" tip="Seconds between the last two clock updates.">
                {t.update_interval?.toFixed(1)} s
              </KV>
              <KV label="Leap status" tip="Normal, or a leap second announced (Insert/Delete); Not synchronised means chrony has no usable source.">
                {t.leap || "—"}
              </KV>
              <KV label="Reference time" tip="When the last measurement from the source was processed (UTC).">
                {t.ref_time || "—"}
              </KV>
            </dl>
          ) : (
            <p className="px-4 py-3 text-[13px] text-fg-muted">No tracking data.</p>
          )}
        </Card>

        <Card>
          <CardHeader title="Sources" description="chronyc sources: every time source and how chrony uses it." />
          {st.sources.length === 0 ? (
            <p className="px-4 py-3 text-[13px] text-fg-muted">No sources.</p>
          ) : (
            <Table>
              <thead>
                <tr>
                  <Th>Source</Th>
                  <Th>State</Th>
                  <Th className="text-right">Stratum</Th>
                  <Th className="text-right">
                    <Tip content="chrony polls every 2^poll seconds.">
                      <span className="cursor-help">Poll</span>
                    </Tip>
                  </Th>
                  <Th className="text-right">
                    <Tip content="Of the last 8 polls, how many got an answer.">
                      <span className="cursor-help">Reach</span>
                    </Tip>
                  </Th>
                  <Th className="text-right">Last sample</Th>
                  <Th className="text-right">Offset</Th>
                  <Th className="text-right">
                    <Tip content="The error margin of the last sample.">
                      <span className="cursor-help">± error</span>
                    </Tip>
                  </Th>
                </tr>
              </thead>
              <tbody>
                {st.sources.map((s) => {
                  const sst = sourceState[s.state] ?? { label: s.state, tone: "neutral" as const, tip: "" };
                  const reach = parseInt(s.reach, 8);
                  const answered = Number.isNaN(reach) ? undefined : reach.toString(2).replace(/0/g, "").length;
                  return (
                    <tr key={s.address}>
                      <Td>
                        <div className="text-[12.5px] break-all">{s.name}</div>
                        {s.name !== s.address && <div className="mono text-[11.5px] break-all text-fg-muted">{s.address}</div>}
                        {s.mode && s.mode !== "^" && <span className="text-[11.5px] text-fg-subtle">{s.mode === "#" ? "reference clock" : s.mode === "=" ? "peer" : s.mode}</span>}
                      </Td>
                      <Td>
                        <Tip content={sst.tip || sst.label}>
                          <span className="cursor-default">
                            <Badge tone={sst.tone}>{sst.label}</Badge>
                          </span>
                        </Tip>{" "}
                        {s.nts && <Badge tone="accent">NTS</Badge>}
                      </Td>
                      <Td className="text-right tabular-nums">{s.stratum}</Td>
                      <Td className="text-right tabular-nums">{fmtInterval(s.poll)}</Td>
                      <Td className="text-right tabular-nums">{answered === undefined ? "—" : `${answered}/8`}</Td>
                      <Td className="text-right tabular-nums text-fg-muted">{s.last_rx > 0 && s.last_rx < 4e9 ? `${fmtAgo(s.last_rx)} ago` : "—"}</Td>
                      <Td className="text-right tabular-nums">{fmtOffset(s.offset)}</Td>
                      <Td className="text-right tabular-nums text-fg-muted">{fmtOffset(s.error)}</Td>
                    </tr>
                  );
                })}
              </tbody>
            </Table>
          )}
        </Card>

        <Card>
          <CardHeader title="Source statistics" description="chronyc sourcestats: what chrony has learnt of each source from its recent samples." />
          {(st.sourcestats ?? []).length === 0 ? (
            <p className="px-4 py-3 text-[13px] text-fg-muted">No samples yet.</p>
          ) : (
            <Table>
              <thead>
                <tr>
                  <Th>Source</Th>
                  <Th className="text-right">
                    <Tip content="Samples kept for this source.">
                      <span className="cursor-help">Samples</span>
                    </Tip>
                  </Th>
                  <Th className="text-right">
                    <Tip content="Runs of residuals with the same sign: few runs mean the samples don't fit a straight line.">
                      <span className="cursor-help">Runs</span>
                    </Tip>
                  </Th>
                  <Th className="text-right">
                    <Tip content="The time between the oldest and newest sample.">
                      <span className="cursor-help">Span</span>
                    </Tip>
                  </Th>
                  <Th className="text-right">
                    <Tip content="The source's frequency relative to the host clock, in ppm.">
                      <span className="cursor-help">Frequency</span>
                    </Tip>
                  </Th>
                  <Th className="text-right">
                    <Tip content="The error bound of that frequency, in ppm.">
                      <span className="cursor-help">Freq. skew</span>
                    </Tip>
                  </Th>
                  <Th className="text-right">Offset</Th>
                  <Th className="text-right">
                    <Tip content="The estimated standard deviation of the samples.">
                      <span className="cursor-help">Std dev</span>
                    </Tip>
                  </Th>
                </tr>
              </thead>
              <tbody>
                {(st.sourcestats ?? []).map((s) => (
                  <tr key={s.address}>
                    <Td className="mono text-[12.5px] break-all">{s.address}</Td>
                    <Td className="text-right tabular-nums">{s.samples}</Td>
                    <Td className="text-right tabular-nums">{s.runs}</Td>
                    <Td className="text-right tabular-nums">{fmtAgo(Math.round(s.span))}</Td>
                    <Td className="text-right tabular-nums">{s.frequency.toFixed(3)} ppm</Td>
                    <Td className="text-right tabular-nums">{s.freq_skew.toFixed(3)} ppm</Td>
                    <Td className="text-right tabular-nums">{fmtOffset(s.offset)}</Td>
                    <Td className="text-right tabular-nums">{fmtOffset(s.std_dev)}</Td>
                  </tr>
                ))}
              </tbody>
            </Table>
          )}
        </Card>

        <Card>
          <CardHeader
            title="NTP clients"
            description="chronyc clients: the hosts that asked this host for the time (the base stations), newest first. chronyd keeps them while it runs."
          />
          {clients.length === 0 ? (
            <p className="px-4 py-3 text-[13px] text-fg-muted">
              No client has asked yet.{" "}
              {ntpAddress
                ? `Point the base stations' NTP at ${ntpAddress}.`
                : "Give the core plan an NTP service address (core plan, addresses) so the base stations have one to ask, or allow clients on the Settings tab."}
            </p>
          ) : (
            <Table>
              <thead>
                <tr>
                  <Th>Client</Th>
                  <Th className="text-right">
                    <Tip content="NTP requests answered from this client.">
                      <span className="cursor-help">Requests</span>
                    </Tip>
                  </Th>
                  <Th className="text-right">
                    <Tip content="Requests dropped by the rate limit (ratelimit).">
                      <span className="cursor-help">Dropped</span>
                    </Tip>
                  </Th>
                  <Th className="text-right">
                    <Tip content="The client's average interval between requests.">
                      <span className="cursor-help">Interval</span>
                    </Tip>
                  </Th>
                  <Th className="text-right">Last request</Th>
                  <Th className="text-right">
                    <Tip content="NTS-KE (key establishment) connections, for clients using Network Time Security.">
                      <span className="cursor-help">NTS-KE</span>
                    </Tip>
                  </Th>
                  <Th className="text-right">
                    <Tip content="chronyc command and monitoring requests from this client.">
                      <span className="cursor-help">Commands</span>
                    </Tip>
                  </Th>
                </tr>
              </thead>
              <tbody>
                {clients.map((c) => (
                  <tr key={c.address}>
                    <Td className="mono text-[12.5px] break-all">{c.address}</Td>
                    <Td className="text-right tabular-nums">{c.ntp}</Td>
                    <Td className="text-right tabular-nums">{c.dropped || 0}</Td>
                    <Td className="text-right tabular-nums">{fmtInterval(c.interval)}</Td>
                    <Td className="text-right tabular-nums text-fg-muted">{c.last_ntp !== undefined && c.last_ntp !== null ? `${fmtAgo(c.last_ntp)} ago` : "—"}</Td>
                    <Td className="text-right tabular-nums">{c.nts_ke || 0}</Td>
                    <Td className="text-right tabular-nums">{c.cmd || 0}</Td>
                  </tr>
                ))}
              </tbody>
            </Table>
          )}
        </Card>

        {ss && (
          <Card>
            <CardHeader title="Server statistics" description="chronyc serverstats: what this host answered since chronyd started." />
            <dl className="grid grid-cols-2 gap-x-6 gap-y-3 p-4 sm:grid-cols-4">
              <KV label="NTP received" tip="NTP requests received from clients.">{ss.ntp_received}</KV>
              <KV label="NTP dropped" tip="NTP requests dropped (rate limit, or not allowed).">{ss.ntp_dropped}</KV>
              <KV label="Authenticated" tip="NTP requests answered with authentication (symmetric keys or NTS).">{ss.auth_ntp}</KV>
              <KV label="Interleaved" tip="Responses in interleaved mode (more accurate transmit timestamps).">{ss.interleaved_ntp}</KV>
              <KV label="NTS-KE accepted" tip="NTS key-establishment connections accepted.">{ss.nts_ke_accepted}</KV>
              <KV label="NTS-KE dropped" tip="NTS key-establishment connections dropped.">{ss.nts_ke_dropped}</KV>
              <KV label="Commands received" tip="chronyc requests received.">{ss.cmd_received}</KV>
              <KV label="Commands dropped" tip="chronyc requests dropped.">{ss.cmd_dropped}</KV>
              <KV label="Log records dropped" tip="Clients chronyd could not keep track of (clientloglimit reached).">{ss.log_records_dropped}</KV>
            </dl>
          </Card>
        )}
      </div>
    </div>
  );
}
