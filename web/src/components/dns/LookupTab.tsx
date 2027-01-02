// The Lookup tab: ask an EasyDNS name server for a name (POST
// /easydns/lookup), as a phone or a network function would. The active
// EasyDNS node sends the query to ns1, ns2, a floating address, the core's
// DNS address after the handover, or any address. The answer with its
// response code, header flags and sections; the last lookups stay listed.
import { useState } from "react";
import { useMutation } from "@tanstack/react-query";
import { Search } from "lucide-react";
import { api, unwrap } from "@/lib/api";
import type { EasyDNSStatus } from "@/lib/easydns";
import { flagsText, lookupServers, lookupTypes, rcode, type LookupResponse } from "@/lib/dnspage";
import { Badge, Button, Callout, Card, CardHeader, ErrorBox, Field, Input, Select, Switch, Table, Td, Th, Tip } from "@/components/ui";

type Req = { name: string; type: string; server: string; address: string; norec: boolean; tcp: boolean; dnssec: boolean };

function Section({ title, rows }: { title: string; rows: LookupResponse["answer"] }) {
  if (!rows || rows.length === 0) return null;
  return (
    <div>
      <div className="label-caps px-4 pt-3 pb-1">{title}</div>
      <Table>
        <thead>
          <tr>
            <Th>Name</Th>
            <Th>TTL</Th>
            <Th>Type</Th>
            <Th>Data</Th>
          </tr>
        </thead>
        <tbody>
          {rows.map((r, i) => (
            <tr key={`${r.name}-${r.type}-${r.data}-${i}`}>
              <Td className="font-mono text-xs">{r.name}</Td>
              <Td className="tabular-nums">{r.ttl}</Td>
              <Td>
                <Badge>{r.type}</Badge>
              </Td>
              <Td className="font-mono text-xs break-all">{r.data}</Td>
            </tr>
          ))}
        </tbody>
      </Table>
    </div>
  );
}

function Result({ r, req }: { r: LookupResponse; req: Req }) {
  const rc = rcode(r.error ? "" : r.status);
  return (
    <Card>
      <CardHeader
        title={
          <span className="flex flex-wrap items-center gap-2">
            <span className="font-mono text-sm">
              {req.name} {req.type}
            </span>
            <Tip content={rc.explain}>
              <span>
                <Badge tone={rc.tone}>{r.error ? "No Answer" : rc.title}</Badge>
              </span>
            </Tip>
          </span>
        }
        description={
          <span className="flex flex-wrap gap-x-4">
            <span>
              Server: {lookupServers[r.server]?.title ?? r.server}, <span className="font-mono">{r.address}</span>
            </span>
            <span>Asked By: {r.node ? `Node ${r.node.toUpperCase()}` : "EasyDNS"}</span>
            <span>Time: {r.rtt_ms} ms</span>
          </span>
        }
      />
      {r.error && <ErrorBox error={r.error} className="m-4" />}
      {(r.flags ?? []).length > 0 && (
        <div className="flex flex-wrap gap-1.5 px-4 pt-3">
          {flagsText(r.flags).map((f) => (
            <Badge key={f} tone="info">
              {f}
            </Badge>
          ))}
        </div>
      )}
      <Section title="Answer" rows={r.answer} />
      <Section title="Authority" rows={r.authority} />
      <Section title="Additional" rows={r.additional} />
      {!r.error && (r.answer ?? []).length === 0 && <p className="px-4 py-3 text-sm text-fg-muted">No records of this type in the answer.</p>}
    </Card>
  );
}

export function LookupTab({ status }: { status?: EasyDNSStatus }) {
  const pair = status?.mode === "pair";
  const [req, setReq] = useState<Req>({ name: "", type: "A", server: "ns1", address: "", norec: true, tcp: false, dnssec: false });
  const [history, setHistory] = useState<{ req: Req; res: LookupResponse }[]>([]);
  const set = <K extends keyof Req>(k: K, v: Req[K]) => setReq((r) => ({ ...r, [k]: v }));
  const look = useMutation({
    mutationFn: (r: Req) =>
      unwrap(
        api.POST("/easydns/lookup", {
          body: {
            name: r.name.trim(),
            type: r.type,
            server: r.server as never,
            address: r.server === "address" ? r.address.trim() : undefined,
            norec: r.norec,
            tcp: r.tcp,
            dnssec: r.dnssec,
          },
        }),
      ),
    onSuccess: (res, r) => setHistory((h) => [{ req: r, res }, ...h].slice(0, 10)),
  });
  const servers = Object.keys(lookupServers).filter((s) => (s !== "ns2" || pair) && s !== "dns");
  const addressOf = (s: string) =>
    s === "ns1"
      ? status?.addresses?.nodes?.[0]?.loopback
      : s === "ns2"
        ? status?.addresses?.nodes?.[1]?.loopback
        : s === "auth"
          ? status?.floating?.auth || status?.addresses?.auth
          : s === "recursive"
            ? status?.floating?.recursive || status?.addresses?.recursive
            : undefined;

  if (!status?.adopted) {
    return <Callout tone="info">Lookups go through the EasyDNS servers this core owns: claim them on the EasyDNS Servers tab first.</Callout>;
  }
  return (
    <div className="space-y-4">
      <Card>
        <CardHeader
          title="Look a Name Up"
          description="EasyDNS's active node sends the query (its own lookup tool) to the server chosen, as a phone or a network function would ask."
        />
        <form
          className="grid gap-3 p-4 sm:grid-cols-[2fr_8rem_14rem_auto]"
          onSubmit={(e) => {
            e.preventDefault();
            if (req.name.trim()) look.mutate(req);
          }}
        >
          <Field label="Name">
            <Input
              placeholder="amf.5gc.mnc001.mcc001.3gppnetwork.org"
              value={req.name}
              onChange={(e) => set("name", e.target.value)}
              className="font-mono"
              aria-label="Name"
            />
          </Field>
          <Field label="Type">
            <Select value={req.type} onChange={(e) => set("type", e.target.value)} aria-label="Type">
              {lookupTypes.map((t) => (
                <option key={t}>{t}</option>
              ))}
            </Select>
          </Field>
          <Field label="Server" hint={lookupServers[req.server]?.explain}>
            <Select value={req.server} onChange={(e) => set("server", e.target.value)} aria-label="Server">
              {servers.map((s) => (
                <option key={s} value={s}>
                  {lookupServers[s].title}
                  {addressOf(s) ? `: ${addressOf(s)}` : ""}
                </option>
              ))}
            </Select>
          </Field>
          <div className="flex items-start pt-5">
            <Button type="submit" loading={look.isPending} disabled={!req.name.trim() || (req.server === "address" && !req.address.trim())}>
              <Search className="size-4" /> Look Up
            </Button>
          </div>
          {req.server === "address" && (
            <Field label="Address">
              <Input placeholder="192.0.2.53" value={req.address} onChange={(e) => set("address", e.target.value)} className="font-mono" aria-label="Address" />
            </Field>
          )}
          <div className="flex flex-wrap items-center gap-5 sm:col-span-4">
            <Tip content="Asks without the RD flag: the server answers from the zones it holds only, as a resolver asking an authoritative server would.">
              <label className="flex items-center gap-2 text-sm">
                <Switch checked={req.norec} onCheckedChange={(b) => set("norec", b)} label="No Recursion" /> No Recursion
              </label>
            </Tip>
            <Tip content="Asks over TCP instead of UDP (large answers, or to test the server's TCP listener).">
              <label className="flex items-center gap-2 text-sm">
                <Switch checked={req.tcp} onCheckedChange={(b) => set("tcp", b)} label="TCP" /> TCP
              </label>
            </Tip>
            <Tip content="Asks for DNSSEC records (the DO bit): signatures come back with the answer when the zone is signed.">
              <label className="flex items-center gap-2 text-sm">
                <Switch checked={req.dnssec} onCheckedChange={(b) => set("dnssec", b)} label="DNSSEC" /> DNSSEC
              </label>
            </Tip>
          </div>
        </form>
        {look.error && <ErrorBox error={look.error} className="mx-4 mb-4" />}
      </Card>
      {history.map((h, i) => (
        <Result key={i} r={h.res} req={h.req} />
      ))}
    </div>
  );
}
