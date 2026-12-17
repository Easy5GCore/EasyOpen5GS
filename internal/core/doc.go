// Package core turns one desired-state Site (the "core plan") into the
// complete Open5GS host configuration: /etc/open5gs/*.yaml, the
// freeDiameter peer files, the BIND configuration and zones that name every
// service, the resolver routing, the NFs' start-order drop-ins, the ogstun
// systemd-networkd files, the UE NAT nftables file and the sysctl drop-in.
// It is pure: no I/O, no host access. What it needs from the host comes in
// as HostFacts.
//
// # Addresses and names
//
// Every listener address comes from one address map (addrMap); L2 and L3
// differ only in how that map is filled. The rendered files never use those
// addresses directly: they use DNS names (NameOf) in the core's 3GPP zones
// (TS 23.003), which the appliance's own BIND serves and systemd-resolved
// routes to it:
//
//	<nf>.5gc.mnc<MNC>.mcc<MCC>.3gppnetwork.org   NRF, SCP, AMF, SMF, UPF, AUSF, UDM, UDR, PCF, NSSF, BSF
//	<nf>.epc.mnc<MNC>.mcc<MCC>.3gppnetwork.org   MME, SGW-C, SGW-U, HSS, PCRF (+ smf, pgw, upf aliases)
//	s1mme.mme / s1u.sgwu (epc), n2.amf / n3.upf (5gc)   the RAN-facing listeners
//	metrics.<nf>.<zone>                           each NF's Prometheus server
//
// plus TS 23.003 node and pool names (mmec<MMEC>.mmegi<MMEGI>.mme.epc,
// pt<P>.set<S>.region<R>.amfi.5gc, set<S>.region<R>.amfset.5gc) and APN
// names (<dnn>.apn.epc). Every SBI URI, PFCP and GTP-C peer, NSSF NSI URI,
// server and metrics address in /etc/open5gs is a name; Open5GS 2.8 resolves
// them with getaddrinfo when it starts (PFCP peers use FQDN node IDs), so
// BIND starts before the NFs (drop-ins: Wants/After named.service). The
// Diameter identities are <nf>.epc.mnc<MNC>.mcc<MCC>.3gppnetwork.org in that
// realm, and freeDiameter finds its peers by resolving their identity
// (ConnectPeer without ConnectTo).
//
// The literals that remain, because the software needs them:
//   - freeDiameter ListenOn: it takes an IP only (no host name), and the
//     four freeDiameter daemons share the host, so each binds its own
//     address (in L2 the package default loopbacks 127.0.0.x).
//   - The Rx peer (EasyIMS's P-CSCF) ConnectTo, when its address is given:
//     its identity is in the IMS domain, which only EasyIMS's DNS knows.
//   - UE-facing data: UE pools and gateways, the DNS servers and P-CSCF
//     addresses the SMF hands to UEs (they go into PCO/NAS as addresses).
//   - BIND itself listens on 127.0.0.1 (/etc/bind), and the resolver drop-in
//     points at it.
//
// L2 (simple): every NF keeps the Open5GS package default loopback
// (mme 127.0.0.2, sgwc .3, smf .4, amf .5, sgwu .6, upf .7, hss .8,
// pcrf .9, nrf .10, ausf .11, udm .12, pcf .13, nssf .14, bsf .15,
// udr .20, scp .200) as its zone record. Only the four RAN-facing listeners
// move to the addresses the user picked: S1-MME (MME S1AP), S1-U (SGW-U
// GTP-U), N2 (AMF NGAP) and N3 (UPF GTP-U). S1-MME and N2 may share an IP
// (SCTP 36412 vs 38412); in "both" S1-U and N3 must differ, as SGW-U and
// UPF both bind UDP 2152.
//
// L3 (routed): every enabled NF gets its own /32 from the service block,
// held by its own dummy interface (dummy-<nf>; BIND's by dummy-dns) and advertised into OSPF over the
// transit interface. Each NF binds all its listeners on its /32 and its
// names resolve to it. The host's own traffic to OSPF-learned destinations
// leaves from one NF's /32 (L3.SourceNF, the SCP by default; FRR set src).
//
// UE pools never go into OSPF. The DNNs marked Announce are announced over
// BGP to the BGP neighbors only (site.bgp, plus EasyIMS from the IMS
// sub-document), from ogstun's connected routes, in both modes.
//
// In both modes the metrics servers bind 127.0.9.<n>:9090, n being the
// NF's position in the canonical order (mme 1 ... bsf 16), so metrics
// never leave the host.
package core
