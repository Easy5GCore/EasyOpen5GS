// Package cputopo reads this host's CPU and NUMA topology, its data NICs'
// NUMA nodes, queues and queue IRQs, where the user plane's threads (and the
// rest of the core) run, and per-CPU utilisation. It reads the local OS only
// (/sys and /proc under Reader.Root), never a hypervisor API: inside a VM it
// sees the topology the hypervisor presents.
//
// Everything is read-only. The API (GET /system/cpu) serves a Snapshot; the
// CPU suggestion (GET /core/cpu-suggestion) uses the Topology.
package cputopo

// Snapshot is the CPU & NUMA view of the System page.
type Snapshot struct {
	Topology Topology   `json:"topology"`
	Virt     Virt       `json:"virtualization"`
	NICs     []NIC      `json:"nics" doc:"Network interfaces backed by a device (a NIC, or a VLAN, bond or bridge over one), by name"`
	Threads  []Thread   `json:"threads" doc:"The UPF's and SGW-U's main threads and workers, then one entry per other Open5GS process and MongoDB"`
	Usage    []CPUUsage `json:"usage" doc:"Per-CPU utilisation over the last sample, by CPU number (online CPUs only)"`
	Problems []string   `json:"problems" doc:"What could not be read (the rest is still shown)"`
}

// Topology is sockets, NUMA nodes, physical cores and logical CPUs.
type Topology struct {
	CPUs     []CPU    `json:"cpus" doc:"Every present CPU, online or not, by CPU number"`
	Sockets  []Socket `json:"sockets" doc:"Physical packages (physical_package_id), each with the NUMA nodes its CPUs are on"`
	Nodes    []Node   `json:"nodes" doc:"NUMA nodes with CPUs or memory, by id (one node 0 when the kernel has no NUMA)"`
	Online   []int    `json:"online" doc:"Online CPUs"`
	Offline  []int    `json:"offline" doc:"Present CPUs that are offline"`
	Isolated []int    `json:"isolated" doc:"CPUs isolated from the scheduler (isolcpus, /sys/devices/system/cpu/isolated)"`
	// ThreadsPerCore is the most threads one physical core has (1: no SMT).
	ThreadsPerCore int `json:"threads_per_core" doc:"The most online threads of one physical core (1: no SMT / Hyper-Threading)"`
}

// CPU is one logical CPU.
type CPU struct {
	ID       int   `json:"id"`
	Online   bool  `json:"online"`
	Isolated bool  `json:"isolated"`
	Socket   int   `json:"socket" doc:"physical_package_id; -1: unknown (offline)"`
	Die      int   `json:"die" doc:"die_id; 0 when the kernel has none"`
	Node     int   `json:"node" doc:"NUMA node; -1: unknown"`
	CoreID   int   `json:"core_id" doc:"core_id within its socket (and die); -1: unknown (offline)"`
	Siblings []int `json:"siblings" doc:"thread_siblings_list: the logical CPUs of its physical core, itself included"`
}

// Socket is one physical package.
type Socket struct {
	ID    int          `json:"id"`
	Nodes []SocketNode `json:"nodes" doc:"The NUMA nodes that hold this socket's CPUs, by id"`
}

// SocketNode is the part of a NUMA node inside one socket.
type SocketNode struct {
	Node  int    `json:"node"`
	Cores []Core `json:"cores" doc:"Physical cores, by their first CPU number"`
}

// Core is one physical core: its logical CPUs (SMT threads).
type Core struct {
	CoreID int   `json:"core_id"`
	CPUs   []int `json:"cpus" doc:"Its online logical CPUs, ascending"`
}

// Node is one NUMA node.
type Node struct {
	ID        int    `json:"id"`
	CPUs      []int  `json:"cpus" doc:"Its online CPUs"`
	MemTotal  uint64 `json:"mem_total" doc:"Memory of the node in bytes (0: unknown)"`
	MemFree   uint64 `json:"mem_free" doc:"Free memory of the node in bytes"`
	Distances []int  `json:"distances" doc:"SLIT distance to each node, by node id (10: local)"`
}

// Virt says whether this host is a virtual machine.
type Virt struct {
	VM      bool   `json:"vm" doc:"This host is a virtual machine: the topology is what the hypervisor presents"`
	Kind    string `json:"kind" doc:"The hypervisor as systemd-detect-virt names it (kvm, vmware, microsoft, xen, oracle, amazon, google...); empty on bare metal or when unknown"`
	Vendor  string `json:"vendor" doc:"DMI system vendor"`
	Product string `json:"product" doc:"DMI product name"`
}

// NIC is a network interface backed by a device.
type NIC struct {
	Name     string   `json:"name"`
	Via      string   `json:"via" doc:"For a VLAN, bond or bridge: the device interface its NUMA node and IRQs come from; empty for the device itself"`
	Device   string   `json:"device" doc:"The bus device (PCI address), empty when unknown"`
	Driver   string   `json:"driver"`
	Node     int      `json:"node" doc:"NUMA node of the device; -1: unknown (one node, or the firmware doesn't say)"`
	RxQueues int      `json:"rx_queues"`
	TxQueues int      `json:"tx_queues"`
	Roles    []string `json:"roles" doc:"What the core plan carries on it: s1u (4G RAN user plane), n3 (5G RAN user plane), n6 (the data networks' egress)"`
	IRQs     []IRQ    `json:"irqs" doc:"The device's queue interrupts (MSI/MSI-X vectors), configuration vectors left out"`
}

// IRQ is one interrupt of a NIC and where it may and does fire.
type IRQ struct {
	IRQ       int    `json:"irq"`
	Name      string `json:"name" doc:"As in /proc/interrupts (virtio3-input.0, ens1f0-TxRx-0...)"`
	Affinity  []int  `json:"affinity" doc:"smp_affinity_list: the CPUs it may fire on"`
	Effective []int  `json:"effective" doc:"effective_affinity_list: the CPUs it fires on now (empty: unknown)"`
}

// Thread roles.
const (
	RoleUPFWorker  = "upf-worker"
	RoleUPFMain    = "upf-main"
	RoleSGWUWorker = "sgwu-worker"
	RoleSGWUMain   = "sgwu-main"
	RoleControl    = "control"
	RoleDatabase   = "database"
)

// Thread is a thread of the user plane, or one other core process.
type Thread struct {
	Role    string `json:"role" enum:"upf-worker,upf-main,sgwu-worker,sgwu-main,control,database"`
	NF      string `json:"nf" doc:"upf, sgwu, the control-plane function (amf, smf...), or mongod"`
	PID     int    `json:"pid"`
	TID     int    `json:"tid"`
	Name    string `json:"name" doc:"The thread's name (glbx-fwd-0, glbx-relay-1, open5gs-upfd...)"`
	Worker  int    `json:"worker" doc:"The worker number N of glbx-fwd-N or glbx-relay-N; -1 for other threads"`
	Allowed []int  `json:"allowed" doc:"The CPUs it may run on (Cpus_allowed_list)"`
	LastCPU int    `json:"last_cpu" doc:"The CPU it last ran on; -1: unknown"`
	Threads int    `json:"threads" doc:"For control and database entries: the process's thread count; 1 otherwise"`
}

// CPUUsage is one CPU's utilisation.
type CPUUsage struct {
	CPU  int     `json:"cpu"`
	Busy float64 `json:"busy" doc:"Percent of the sample the CPU was busy (not idle or waiting for I/O), 0-100"`
}
