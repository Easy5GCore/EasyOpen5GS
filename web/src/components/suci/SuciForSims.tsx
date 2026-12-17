// The 5G SUCI data a batch of new SIMs needs, for the SIM generator: the
// key new SIMs should carry (the newest key the deployed UDM loads) with
// its scheme, key ID and public key, and a download of the full SIM data
// (EF.SUCI_Calc_Info for every loaded key). Public data only.
import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Download, ShieldCheck } from "lucide-react";
import { api, unwrap } from "@/lib/api";
import { useCan } from "@/lib/auth";
import { download } from "@/lib/subscribers";
import { profileOf } from "@/lib/suci";
import { Button, Callout } from "@/components/ui";
import { CopyButton } from "@/components/apidocs/common";

export function SuciForSims() {
  const can = useCan();
  const q = useQuery({ queryKey: ["suci"], queryFn: () => unwrap(api.GET("/core/suci")), enabled: can("config.read") });
  const k = q.data?.sim_key;
  if (!q.data || !q.data.has_5g) return null;
  if (!k) {
    return (
      <Callout tone="warn" title="No SUCI key deployed yet">
        5G SIMs need the home-network public key to conceal their identity. Deploy the keys on the{" "}
        <Link to="/suci" className="text-accent hover:underline">SUCI keys</Link> page first.
      </Callout>
    );
  }
  const p = profileOf(k.scheme);
  const save = async () => {
    const d = await unwrap(api.GET("/core/suci/sim-data"));
    download("suci-sim-data.json", JSON.stringify(d, null, 2) + "\n", "application/json");
  };
  return (
    <div className="rounded-md border border-line bg-surface-2/60 px-3 py-2.5 text-xs">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <span className="inline-flex items-center gap-1.5 font-medium text-fg">
          <ShieldCheck className="size-3.5 text-ok" /> 5G SUCI for these SIMs: protection scheme {k.scheme} ({p.name}), key ID {k.id}
        </span>
        <Button size="sm" variant="ghost" onClick={() => void save()} title="EF.SUCI_Calc_Info and the routing indicator for every key the UDM loads (JSON)">
          <Download className="size-3.5" /> SUCI data
        </Button>
      </div>
      <div className="mt-1 flex items-start gap-1 font-mono break-all text-fg-muted">
        {k.public_key} <CopyButton text={k.public_key} />
      </div>
      <p className="mt-1 text-fg-subtle">
        Give the SIM vendor the scheme, key ID and public key (routing indicator 0000), or the SUCI data file. Details on the{" "}
        <Link to="/suci" className="text-accent hover:underline">SUCI keys</Link> page.
      </p>
    </div>
  );
}
