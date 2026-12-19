// Phone command builder (iperf3 Help tab): the iperf3 client sets the rate,
// streams, duration and direction, so the phone needs the exact command. This
// builds it from the plan in force, checks it against the server's limits and
// explains every flag.
import { useState } from "react";
import { Copy } from "lucide-react";
import { toast } from "sonner";
import { Button, Callout, Card, CardHeader, Field, Input, Select } from "@/components/ui";
import { buildPhoneCommand, EMPTY_CMD, type CmdForm } from "@/lib/iperfcmd";

type Endpoint = { dnn: string; address: string; ports: number[] };

export function PhoneCommandBuilder({ endpoints, maxDuration, bitrateLimit }: { endpoints: Endpoint[]; maxDuration: number; bitrateLimit: number }) {
  const [f, setF] = useState<CmdForm>({ ...EMPTY_CMD });
  const set = (p: Partial<CmdForm>) => setF((x) => ({ ...x, ...p }));
  const ep = endpoints.find((e) => e.address === f.address) ?? endpoints[0];
  const form: CmdForm = { ...f, address: ep?.address ?? "", port: f.port === "" && ep ? String(ep.ports[0]) : f.port };
  const r = buildPhoneCommand(form, { maxDuration, bitrateLimit });
  const copy = () => void navigator.clipboard?.writeText(r.command).then(() => toast.success("Copied"));
  return (
    <Card>
      <CardHeader
        title="Command builder"
        description="The phone's iperf3 client sets the rate (-b), the streams, the length and the direction; the core's server can only cap the rate. Set them here and copy the exact command. To have the core control the rate, use the Run test tab instead."
      />
      <div className="space-y-4 p-4">
        <div className="grid gap-3 md:grid-cols-3 lg:grid-cols-4">
          <Field label="Data network" hint="The network the phone's session is on: its gateway address is the server.">
            <Select
              aria-label="Data network"
              value={ep?.address ?? ""}
              onChange={(e) => {
                const n = endpoints.find((x) => x.address === e.target.value);
                set({ address: e.target.value, port: n ? String(n.ports[0]) : f.port });
              }}
            >
              {endpoints.map((e) => (
                <option key={e.address} value={e.address}>
                  {e.dnn} ({e.address})
                </option>
              ))}
            </Select>
          </Field>
          <Field label="Instance port" hint="One port per server instance; each serves one test at a time.">
            {ep && ep.ports.length > 0 ? (
              <Select aria-label="Instance port" value={form.port} onChange={(e) => set({ port: e.target.value })}>
                {ep.ports.map((p) => (
                  <option key={p} value={p}>
                    {p}
                  </option>
                ))}
              </Select>
            ) : (
              <Input aria-label="Instance port" inputMode="numeric" value={f.port} onChange={(e) => set({ port: e.target.value })} />
            )}
          </Field>
          <Field label="Protocol" hint="UDP sends at a fixed rate and measures loss and jitter; TCP finds the rate itself.">
            <Select aria-label="Protocol" value={f.protocol} onChange={(e) => set({ protocol: e.target.value as CmdForm["protocol"] })}>
              <option value="tcp">TCP</option>
              <option value="udp">UDP</option>
            </Select>
          </Field>
          <Field label="Direction" hint="From the phone's view.">
            <Select aria-label="Direction" value={f.direction} onChange={(e) => set({ direction: e.target.value as CmdForm["direction"] })}>
              <option value="upload">Phone upload (phone sends)</option>
              <option value="download">Phone download (-R: core sends)</option>
              <option value="bidir">Both at once (--bidir)</option>
            </Select>
          </Field>
          <Field label={f.protocol === "udp" ? "Rate (Mbit/s), required" : "Rate (Mbit/s), optional"} hint={bitrateLimit > 0 ? `The server limits one instance to ${bitrateLimit} Mbit/s.` : "Per stream. TCP: empty is as fast as possible."}>
            <Input aria-label="Rate in Mbit/s" inputMode="decimal" placeholder="2" value={f.rateMbit} onChange={(e) => set({ rateMbit: e.target.value })} />
          </Field>
          <Field label="Duration (s)" hint={maxDuration > 0 ? `The server refuses more than ${maxDuration} s.` : "No server limit."}>
            <Input aria-label="Duration in seconds" inputMode="numeric" value={f.duration} onChange={(e) => set({ duration: e.target.value })} />
          </Field>
          <Field label="Streams" hint="Parallel streams (-P); empty: 1.">
            <Input aria-label="Streams" inputMode="numeric" value={f.streams} onChange={(e) => set({ streams: e.target.value })} />
          </Field>
          <Field label="Packet or buffer length (bytes)" hint="-l; empty: iperf3's default (128 KiB TCP, 1460 UDP).">
            <Input aria-label="Length in bytes" inputMode="numeric" value={f.length} onChange={(e) => set({ length: e.target.value })} />
          </Field>
          <Field label="Report interval (s)" hint="-i; empty: 1.">
            <Input aria-label="Interval in seconds" inputMode="decimal" value={f.interval} onChange={(e) => set({ interval: e.target.value })} />
          </Field>
        </div>
        {endpoints.length === 0 && <Callout tone="warn" title="No address to serve on">Turn the iperf3 server on and deploy it: the command needs a gateway address.</Callout>}
        {r.errors.map((e) => (
          <Callout key={e} tone="err">
            {e}
          </Callout>
        ))}
        {r.warnings.map((w) => (
          <Callout key={w} tone="warn">
            {w}
          </Callout>
        ))}
        <div className="flex items-center justify-between gap-3 rounded-md border border-line bg-surface-2 p-3">
          <code className="mono break-all text-sm" data-testid="phone-command">
            {r.command}
          </code>
          <Button variant="outline" size="sm" disabled={r.errors.length > 0} onClick={copy} aria-label="Copy the command">
            <Copy className="size-3.5" /> Copy
          </Button>
        </div>
        <dl className="divide-y divide-line text-sm">
          {r.tokens.map((t) => (
            <div key={t.text} className="grid gap-1 py-1.5 md:grid-cols-[14rem_1fr]">
              <dt>
                <code className="mono">{t.text}</code>
              </dt>
              <dd className="text-fg-muted">{t.explain}</dd>
            </div>
          ))}
        </dl>
      </div>
    </Card>
  );
}
