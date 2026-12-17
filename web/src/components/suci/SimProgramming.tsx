// The SUCI keys page's "SIM programming" tab: for one key or for every key
// the UDM loads, what the SIM vendor (or pySim) needs: the scheme and key
// ID, the public key, EF.SUCI_Calc_Info (pySim JSON and hex), the routing
// indicator, the USIM services, and the UERANSIM test-UE fields.
import { useQuery } from "@tanstack/react-query";
import { api, unwrap } from "@/lib/api";
import { profileOf, pySimJSON, pySimSteps, routingIndicatorHex, ueransimYaml } from "@/lib/suci";
import { Callout, Card, CardHeader, ErrorBox, Select, Spinner, Table, Td, Th } from "@/components/ui";
import { CopyButton } from "@/components/apidocs/common";
import { KeyValue, type SUCIKey } from "./KeyCard";

function Code({ text, label }: { text: string; label: string }) {
  return (
    <div className="relative rounded-md border border-line bg-surface-2">
      <CopyButton text={text} label={`Copy ${label}`} className="absolute top-1 right-1 bg-surface-2" />
      <pre className="p-3 pr-32 font-mono text-[12px] break-all whitespace-pre-wrap text-fg">{text}</pre>
    </div>
  );
}

export function SimProgramming({ keys, keyId, onKeyId }: { keys: SUCIKey[]; keyId: number; onKeyId: (id: number) => void }) {
  const q = useQuery({
    queryKey: ["suci-sim-data", keyId],
    queryFn: () =>
      keyId
        ? unwrap(api.GET("/core/suci/keys/{id}/sim-data", { params: { path: { id: keyId } } }))
        : unwrap(api.GET("/core/suci/sim-data")),
  });
  const d = q.data;
  const first = d?.keys[0];
  return (
    <div className="flex flex-col gap-4">
      <Card>
        <CardHeader
          title="Which key"
          description="A SIM can carry several keys in priority order. Give new SIMs every key the UDM loads (newest first), or pick one key."
          actions={
            <Select aria-label="Key" value={keyId} onChange={(e) => onKeyId(Number(e.target.value))} className="w-auto min-w-72">
              <option value={0}>Every key the UDM loads (recommended)</option>
              {keys.map((k) => (
                <option key={k.id} value={k.id}>
                  Key {k.id}, profile {profileOf(k.scheme).letter} ({k.status}){k.label ? `: ${k.label}` : ""}
                </option>
              ))}
            </Select>
          }
        />
        {q.isLoading && (
          <div className="p-4">
            <Spinner />
          </div>
        )}
        <ErrorBox error={q.error} className="m-4" />
        {d && d.warnings.length > 0 && (
          <div className="p-4 pb-0">
            <Callout tone="warn" title="Not ready for SIMs">
              <ul className="list-disc pl-5">
                {d.warnings.map((w) => (
                  <li key={w}>{w}</li>
                ))}
              </ul>
            </Callout>
          </div>
        )}
        {d && (
          <div className="flex flex-col gap-2.5 p-4">
            <KeyValue
              label="Routing indicator"
              value={d.routing_indicator}
              help="EF.Routing_Indicator (TS 31.102 §4.4.11.11): 1 to 4 digits the phone puts in the SUCI so a network with several UDMs can route it. Open5GS has one UDM and ignores it; 0000 means no routing."
            />
            <KeyValue
              label="USIM services"
              mono={false}
              copy="124"
              value={<span>n°124 on; n°125 off (the phone computes the SUCI) or on (the SIM does)</span>}
              help="In the USIM Service Table (EF.UST): n°124 is subscription identifier privacy (the SIM carries the files below); n°125 is SUCI calculation by the USIM. With 124 off the phone sends the null scheme: the identity in clear."
            />
          </div>
        )}
      </Card>

      {d && d.keys.length > 0 && (
        <Card>
          <CardHeader title="Keys on the SIM" description="In priority order: the phone uses the first scheme it supports. The null scheme comes last, as the fallback." />
          <Table>
            <thead>
              <tr>
                <Th>Priority</Th>
                <Th>Protection scheme</Th>
                <Th>Key ID</Th>
                <Th>Public key</Th>
              </tr>
            </thead>
            <tbody>
              {d.ef_suci_calc_info.prot_scheme_id_list.map((s) => {
                const k = s.key_index > 0 ? d.ef_suci_calc_info.hnet_pubkey_list[s.key_index - 1] : undefined;
                return (
                  <tr key={s.priority}>
                    <Td className="tabular-nums">{s.priority}</Td>
                    <Td>
                      {s.identifier} · {s.identifier === 0 ? "null scheme (no concealment)" : profileOf(s.identifier).name}
                    </Td>
                    <Td className="font-mono tabular-nums">{k ? k.hnet_pubkey_identifier : "—"}</Td>
                    <Td className="font-mono text-[12px] break-all">
                      {k ? (
                        <span className="inline-flex items-start gap-1">
                          {k.hnet_pubkey} <CopyButton text={k.hnet_pubkey} />
                        </span>
                      ) : (
                        "—"
                      )}
                    </Td>
                  </tr>
                );
              })}
            </tbody>
          </Table>
        </Card>
      )}

      {d && d.keys.length > 0 && (
        <Card>
          <CardHeader
            title="EF.SUCI_Calc_Info"
            description="The SIM file that holds the list above (TS 31.102 §4.4.11.8). Send the JSON to the SIM vendor, or write it with pySim."
          />
          <div className="flex flex-col gap-3 p-4">
            <p className="text-xs text-fg-muted">
              <b>prot_scheme_id_list</b>: the schemes in order; <b>priority</b> 0 is tried first; <b>identifier</b> is the protection scheme (0
              null, 1 profile A, 2 profile B); <b>key_index</b> points into hnet_pubkey_list, counting from 1 (0 for the null scheme).{" "}
              <b>hnet_pubkey_list</b>: each key's <b>hnet_pubkey_identifier</b> (the key ID) and <b>hnet_pubkey</b> (the public key in hex).
            </p>
            <Code label="JSON" text={pySimJSON(d.ef_suci_calc_info, true)} />
            <Code label="one line" text={pySimJSON(d.ef_suci_calc_info)} />
            <Code label="hex" text={d.ef_suci_calc_info_hex} />
            <p className="text-xs text-fg-muted">
              The hex form is the file's content as BER-TLV (A0: the scheme list, A1: the keys); the card fills the rest of the file with FF.
            </p>
          </div>
        </Card>
      )}

      {d && d.keys.length > 0 && (
        <Card>
          <CardHeader
            title="With pySim-shell"
            description="A worked session for a programmable USIM (sysmoISIM and similar) where the phone computes the SUCI. Run it yourself: EasyOpen5GS never talks to a card reader."
          />
          <Table>
            <thead>
              <tr>
                <Th>Command</Th>
                <Th>What it does</Th>
              </tr>
            </thead>
            <tbody>
              {pySimSteps(d.ef_suci_calc_info, d.routing_indicator).map((s) => (
                <tr key={s.cmd}>
                  <Td className="max-w-[28rem] font-mono text-[12px] break-all">
                    <span className="inline-flex items-start gap-1">
                      {s.cmd} <CopyButton text={s.cmd} />
                    </span>
                  </Td>
                  <Td className="text-xs text-fg-muted">{s.why}</Td>
                </tr>
              ))}
            </tbody>
          </Table>
          <p className="px-4 py-2 text-xs text-fg-muted">
            EF.Routing_Indicator {d.routing_indicator} is {routingIndicatorHex(d.routing_indicator)} on the card.
          </p>
        </Card>
      )}

      {d?.ueransim && first && (
        <Card>
          <CardHeader
            title="UERANSIM test UE"
            description={`The ue.yaml fields that make a UERANSIM UE conceal its identity with key ${first.id}. Leave the rest of ue.yaml (supi, key, op, …) as it is.`}
          />
          <div className="flex flex-col gap-3 p-4">
            <Code label="ue.yaml" text={ueransimYaml(d.ueransim)} />
            <p className="text-xs text-fg-muted">
              <b>protectionScheme</b>: 1 profile A, 2 profile B (0 sends the identity in clear). <b>homeNetworkPublicKey</b>: the public key in
              hex; for profile B the compressed 66-digit form. <b>homeNetworkPublicKeyId</b>: the key ID. <b>routingIndicator</b>: as on a SIM.
            </p>
          </div>
        </Card>
      )}
    </div>
  );
}
