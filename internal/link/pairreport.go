package link

// PairReport is a high-availability pair as one of its nodes reports it to
// the linked product: EasyOpen5GS puts it in its manifest (pair) and
// EasyIMS sends the same shape in its heartbeat (status.pair), so each HA
// page can draw the other pair. It is status, not content: it stays out of
// the manifest's content hash.
type PairReport struct {
	Node    string            `json:"node" enum:"a,b" doc:"The node that built this report"`
	Nodes   []PairReportNode  `json:"nodes" doc:"Both nodes, a first"`
	Health  *PairReportHealth `json:"health,omitempty" required:"false" doc:"The pair's own links as the reporting node sees them"`
	Service []string          `json:"service,omitempty" required:"false" doc:"The pair's service /32s: the floating addresses its active node announces"`
}

// PairReportNode is one node of the pair.
type PairReportNode struct {
	ID         string `json:"id" enum:"a,b"`
	Hostname   string `json:"hostname,omitempty" required:"false"`
	Role       string `json:"role" doc:"The node's role (an HA role word), unknown when the reporting node cannot tell"`
	Management string `json:"management,omitempty" required:"false" doc:"The node's management address"`
	BGPAddress string `json:"bgp_address,omitempty" required:"false" doc:"The node's BGP loopback: the address the linked product peers with"`
	Version    string `json:"version,omitempty" required:"false" doc:"The node's product version; empty when unknown"`
	Holds      *bool  `json:"holds,omitempty" required:"false" doc:"The node announces the service /32s now; absent when the reporting node cannot tell"`
}

// PairReportHealth is the pair's link, heartbeat and replication; a field
// the reporting node cannot tell is left out.
type PairReportHealth struct {
	LinkUp                *bool    `json:"link_up,omitempty" required:"false" doc:"The pair link (WireGuard) is up"`
	HeartbeatUp           *bool    `json:"heartbeat_up,omitempty" required:"false" doc:"The management heartbeat is heard"`
	ReplicationOK         *bool    `json:"replication_ok,omitempty" required:"false" doc:"The standby's databases follow the active's"`
	ReplicationLagSeconds *float64 `json:"replication_lag_seconds,omitempty" required:"false"`
	ReplicationFrom       string   `json:"replication_from,omitempty" required:"false" enum:",a,b" doc:"The node the data is copied from (the active one)"`
}
