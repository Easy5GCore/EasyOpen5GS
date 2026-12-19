// The iperf3 server's settings, one card for both places that edit them: the
// Data networks step of the core plan and the iperf3 page's Server tab. They
// edit the same core-plan block (site.iperf), so there is one source of truth;
// a deployment restarts only the iperf3 unit and opens its firewall ports.
import { Activity } from "lucide-react";
import type { CoreIPerf as IPerf } from "@/lib/api";
import { firstHost } from "@/lib/core";
import { iperfEndpoints, iperfPortRange, IPERF_DEFAULTS } from "@/lib/iperf";
import { Badge, Card, CardHeader, Field, Switch } from "@/components/ui";
import { fieldError, fieldWarning, NumberInput } from "@/components/core/parts";
import type { StepProps } from "@/components/core/steps";

export function IPerfCard({ site, set, problems }: Pick<StepProps, "site" | "set" | "problems">) {
  const err = (f: string) => fieldError(problems, f);
  const warn = (f: string) => fieldWarning(problems, f);
  const c: IPerf = { ...IPERF_DEFAULTS, ...site.iperf };
  const setC = (fn: (x: IPerf) => void) =>
    set((s) => {
      const x = { ...IPERF_DEFAULTS, ...s.iperf };
      fn(x);
      s.iperf = x;
    });
  const named = c.dnns ?? [];
  const eps = iperfEndpoints(site.dnns, c, (d) => d.gateway || (d.subnet ? firstHost(d.subnet) : ""));
  return (
    <Card>
      <CardHeader
        title={
          <span className="flex items-center gap-2">
            <Activity className="size-4 text-accent" />
            iperf3 server
            {c.enabled && <Badge tone="info">on</Badge>}
          </span>
        }
        description="An iperf3 server on the data networks' gateway addresses (on ogstun): phones run any iperf3 client against it and every test is logged on the iperf3 page with its full statistics and the UE that ran it. iperf3 serves one test at a time, so several instances run on consecutive ports."
      />
      <div className="grid gap-4 p-4 sm:grid-cols-3">
        <Field
          label="iperf3 server"
          hint="Off by default. On: the core runs the iperf3 service and the firewall opens its ports (TCP and UDP) to the UE pools only, never to the management network. Applying restarts only that service, never the Open5GS functions."
        >
          <div className="flex h-8.5 items-center">
            <Switch checked={!!c.enabled} label="iperf3 server" onCheckedChange={(v) => setC((x) => void (x.enabled = v))} />
          </div>
        </Field>
        <Field
          label="First port"
          hint={warn("iperf.base_port") ?? "TCP and UDP port of the first instance, 1024-65535. 0 or empty: 5201, iperf3's default. Instance n listens on this port plus n - 1."}
          error={err("iperf.base_port")}
        >
          <NumberInput value={c.base_port ?? 0} min={0} max={65535} onChange={(v) => setC((x) => void (x.base_port = v))} />
        </Field>
        <Field
          label="Instances"
          hint="Server processes per address, each serving one test at a time, so this many phones can test at once. 1 to 32; 0 or empty: 4."
          error={err("iperf.instances")}
        >
          <NumberInput value={c.instances ?? 0} min={0} max={32} onChange={(v) => setC((x) => void (x.instances = v))} />
        </Field>
        <Field
          label="Receive timeout (s)"
          hint="Seconds a running test may receive no data before the instance ends it (iperf3 --rcv-timeout). 0 or empty: iperf3's default, 120."
          error={err("iperf.receive_timeout")}
        >
          <NumberInput value={c.receive_timeout ?? 0} min={0} max={3600} onChange={(v) => setC((x) => void (x.receive_timeout = v))} />
        </Field>
        <Field
          label="Idle timeout (s)"
          hint="Seconds an instance may sit with a stuck connection before it restarts itself (iperf3 --idle-timeout). 0: never."
          error={err("iperf.idle_timeout")}
        >
          <NumberInput value={c.idle_timeout ?? 0} min={0} max={86400} onChange={(v) => setC((x) => void (x.idle_timeout = v))} />
        </Field>
        <Field
          label="Longest test (s)"
          hint="The longest test a phone may request; a longer request is refused (iperf3 --server-max-duration). 0: no limit."
          error={err("iperf.max_duration")}
        >
          <NumberInput value={c.max_duration ?? 0} min={0} max={86400} onChange={(v) => setC((x) => void (x.max_duration = v))} />
        </Field>
        <Field
          label="Bit rate limit (Mbit/s)"
          hint="Limit of one instance's total bit rate (iperf3 --server-bitrate-limit), to keep one phone from taking the whole link. 0: none."
          error={err("iperf.bitrate_limit")}
        >
          <NumberInput value={c.bitrate_limit ?? 0} min={0} max={100000} onChange={(v) => setC((x) => void (x.bitrate_limit = v))} />
        </Field>
        <div className="sm:col-span-2">
          <Field
            label="Address phones connect to"
            hint={
              c.enabled
                ? "Read-only: the gateway of each chosen data network and the instance ports. The phone must have a session on that network."
                : "Shown once the server is on: the gateway address of each chosen data network and the instance ports."
            }
          >
            <div className="mono flex min-h-8.5 flex-col justify-center text-sm">
              {c.enabled ? (
                eps.map((e) => (
                  <span key={e.dnn}>
                    {e.address} port {iperfPortRange(c)} <span className="text-fg-subtle">({e.dnn})</span>
                  </span>
                ))
              ) : (
                <span className="text-fg-subtle">off</span>
              )}
            </div>
          </Field>
        </div>
        <div className="sm:col-span-3">
          <Field
            label="Data networks"
            hint={
              warn("iperf.dnns") ??
              "Which data networks' gateway addresses serve iperf3. None selected: the first data network that is not for IMS or XCAP (the internet one). A phone reaches only the gateway of the network its session is on."
            }
            error={err("iperf.dnns") ?? (problems ?? []).find((p) => p.field.startsWith("iperf.dnns["))?.message}
          >
            <div className="flex flex-wrap gap-x-6 gap-y-2">
              {site.dnns.map((d) => (
                <div key={d.name} className="flex items-center gap-2 text-sm">
                  <Switch
                    checked={named.some((n) => n.toLowerCase() === d.name.toLowerCase())}
                    label={`Serve iperf3 on ${d.name}`}
                    onCheckedChange={(v) =>
                      setC((x) => {
                        const rest = (x.dnns ?? []).filter((n) => n.toLowerCase() !== d.name.toLowerCase());
                        x.dnns = v ? [...rest, d.name] : rest;
                      })
                    }
                  />
                  <span>
                    {d.name} <span className="mono text-fg-subtle">{d.gateway || (d.subnet ? firstHost(d.subnet) : "")}</span>
                  </span>
                </div>
              ))}
            </div>
          </Field>
        </div>
      </div>
    </Card>
  );
}
