// The banner above the BIND component's files (/config/dns): where BIND
// lives now (the DNS page), and, once EasyDNS is owned, that the handover
// retires it.
import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { api, unwrap } from "@/lib/api";
import { useCan } from "@/lib/auth";
import { bindBanner } from "@/lib/dnspage";
import { useEasyDNS } from "@/components/link/EasyDNSAdoptDialog";
import { Callout } from "@/components/ui";

export function BindBanner() {
  const can = useCan();
  const ed = useEasyDNS(can("easydns.read"));
  const man = useQuery({ queryKey: ["link-dns"], queryFn: () => unwrap(api.GET("/link/dns", { params: { query: {} } })) });
  const banner = bindBanner(!!ed.data?.adopted, man.data?.dns?.mode);
  return (
    <Callout tone={banner ? "warn" : "info"} title={banner ?? undefined} className="mx-5 mt-3">
      This core's BIND is on the{" "}
      <Link to="/dns" search={{ tab: "bind" }} className="font-medium text-accent hover:underline">
        DNS page
      </Link>
      {banner ? ": the handover there makes the EasyDNS servers this core owns the only authoritative DNS, and this BIND a forward-only cache of them." : ", beside the EasyDNS servers this core can own."}
    </Callout>
  );
}
