package netmon

import (
	"math"
	"testing"
	"time"
)

func TestParsePingLine(t *testing.T) {
	cases := []struct {
		line string
		rtt  float64
		kind pingKind
	}{
		{"64 bytes from 192.0.2.5: icmp_seq=1 ttl=64 time=12.3 ms", 12.3, pingReply},
		{"64 bytes from 192.0.2.5: icmp_seq=4 ttl=64 time=0.087 ms", 0.087, pingReply},
		{"no answer yet for icmp_seq=2", 0, pingLost},
		{"PING 192.0.2.5 (192.0.2.5) from 192.0.2.1 : 56(84) bytes of data.", 0, pingOther},
		{"--- 192.0.2.5 ping statistics ---", 0, pingOther},
		{"3 packets transmitted, 2 received, 33% packet loss, time 2002ms", 0, pingOther},
		{"rtt min/avg/max/mdev = 1.000/2.000/3.000/0.500 ms", 0, pingOther},
	}
	for _, c := range cases {
		rtt, kind := parsePingLine(c.line)
		if kind != c.kind {
			t.Errorf("%q: kind %d, want %d", c.line, kind, c.kind)
		}
		if kind == pingReply && math.Abs(rtt-c.rtt) > 1e-9 {
			t.Errorf("%q: rtt %v, want %v", c.line, rtt, c.rtt)
		}
	}
}

func TestParsePingLineLossIsNotAReply(t *testing.T) {
	// A loss summary line mentioning "time 2002ms" (no '='): not a reply.
	if _, kind := parsePingLine("3 packets transmitted, 2 received, time 2002ms"); kind == pingReply {
		t.Fatal("summary line parsed as a reply")
	}
}

func TestJitterRFC3550(t *testing.T) {
	mon := &monitor{now: time.Now}
	for _, rtt := range []float64{10, 20, 30} {
		mon.addRTT(rtt)
	}
	// J0=0; J1 = 0 + (|20-10|-0)/16 = 0.625; J2 = 0.625 + (|30-20|-0.625)/16.
	want := 0.625 + (10-0.625)/16
	if math.Abs(mon.jitter-want) > 1e-9 {
		t.Fatalf("jitter %v, want %v", mon.jitter, want)
	}
}

func TestRTTStats(t *testing.T) {
	mon := &monitor{now: time.Now}
	for _, rtt := range []float64{10, 20, 30} {
		mon.addRTT(rtt)
	}
	l := mon.snapshot()
	if l.RTT.Min != 10 || l.RTT.Max != 30 || math.Abs(l.RTT.Avg-20) > 1e-9 {
		t.Fatalf("rtt stats: min=%v avg=%v max=%v", l.RTT.Min, l.RTT.Avg, l.RTT.Max)
	}
	if l.RTT.Current != 30 {
		t.Errorf("rtt current %v, want 30", l.RTT.Current)
	}
}

func TestLossPercent(t *testing.T) {
	mon := &monitor{now: time.Now}
	mon.addRTT(5) // 1 sent, 0 lost
	mon.addLoss() // 2 sent, 1 lost
	mon.addLoss() // 3 sent, 2 lost
	mon.addRTT(6) // 4 sent, 2 lost
	l := mon.snapshot()
	if math.Abs(l.LossPct-50) > 1e-9 {
		t.Fatalf("loss %v%%, want 50", l.LossPct)
	}
}

func TestRingBufferCap(t *testing.T) {
	var r ring
	for i := 0; i < historyN+50; i++ {
		r.push(float64(i))
	}
	s := r.slice()
	if len(s) != historyN {
		t.Fatalf("ring len %d, want %d", len(s), historyN)
	}
	// The oldest 50 were dropped: first kept is index 50, last is the newest.
	if s[0] != 50 {
		t.Errorf("oldest kept %v, want 50", s[0])
	}
	if s[len(s)-1] != float64(historyN+49) {
		t.Errorf("newest %v, want %v", s[len(s)-1], historyN+49)
	}
}

func TestTickPushesHistoryOldestFirst(t *testing.T) {
	mon := &monitor{now: time.Now}
	for i := 1; i <= 3; i++ {
		mon.setTput(float64(i))
		mon.tick()
	}
	l := mon.snapshot()
	if l.Samples != 3 {
		t.Errorf("samples %d, want 3", l.Samples)
	}
	if got := l.Throughput.History; len(got) != 3 || got[0] != 1 || got[2] != 3 {
		t.Errorf("throughput history %v, want [1 2 3]", got)
	}
	if l.Throughput.Current != 3 {
		t.Errorf("throughput current %v, want 3", l.Throughput.Current)
	}
	// Throughput and jitter carry no min/avg/max.
	if l.Throughput.Min != 0 || l.Throughput.Avg != 0 || l.Throughput.Max != 0 {
		t.Errorf("throughput should have no min/avg/max: %+v", l.Throughput)
	}
}
