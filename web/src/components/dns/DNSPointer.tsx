// The one line on the IMS & voice page where the EasyDNS cards used to be:
// the EasyDNS servers, their link and everything DNS are on the DNS page.
import { Link } from "@tanstack/react-router";
import { Signpost } from "lucide-react";

export function DNSPointer() {
  return (
    <p className="flex items-center gap-2 px-1 text-sm text-fg-muted">
      <Signpost className="size-4 shrink-0" />
      <span>
        EasyDNS (its servers, the records this core publishes, their network and lookups) is on the{" "}
        <Link to="/dns" className="font-medium text-accent hover:underline">
          DNS page
        </Link>
        .
      </span>
    </p>
  );
}
