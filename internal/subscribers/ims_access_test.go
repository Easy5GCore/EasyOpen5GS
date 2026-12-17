package subscribers

import (
	"context"
	"slices"
	"strings"
	"testing"
)

func sessionOf(t *testing.T, sub *Subscriber, dnn string) SubscriberSession {
	t.Helper()
	for _, sl := range sub.Slices {
		for _, ss := range sl.Sessions {
			if ss.DNN == dnn {
				return ss
			}
		}
	}
	t.Fatalf("no %s session", dnn)
	return SubscriberSession{}
}

func TestSessionDefaultsByPurpose(t *testing.T) {
	ctx := context.Background()
	s, _ := newTestStore()
	// Without a hook a DNN named ims is the IMS one.
	in := basicInput("001010000000001")
	in.Slices[0].Sessions = append(in.Slices[0].Sessions, SubscriberSessionInput{DNN: "ims"})
	got, err := s.Create(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	ims, web := sessionOf(t, got, "ims"), sessionOf(t, got, "internet")
	if ims.QCI != 5 || ims.ARPPriority != 1 || ims.ARPCapability != 1 || ims.ARPVulnerability != 1 || ims.AMBRULMbps != 10 || ims.AMBRDLMbps != 10 {
		t.Errorf("ims session: %+v", ims)
	}
	if web.QCI != 9 || web.ARPPriority != 8 || web.AMBRDLMbps != 1000 {
		t.Errorf("internet session: %+v", web)
	}
	// The core plan names the purposes: voice is the IMS DNN here.
	s.SetDNNPurposes(func(context.Context) map[string]string {
		return map[string]string{"voice": PurposeIMS, "ims": PurposeData}
	})
	in = basicInput("001010000000002")
	in.Slices[0].Sessions = append(in.Slices[0].Sessions, SubscriberSessionInput{DNN: "Voice"}, SubscriberSessionInput{DNN: "ims", QCI: 7})
	got, err = s.Create(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if v := sessionOf(t, got, "Voice"); v.QCI != 5 || v.ARPPriority != 1 {
		t.Errorf("voice session: %+v", v)
	}
	if v := sessionOf(t, got, "ims"); v.QCI != 7 || v.ARPPriority != 8 {
		t.Errorf("explicit QCI and data purpose: %+v", v)
	}
	// Explicit values win; an update keeps the purpose defaults too.
	up := got.input()
	up.Slices[0].Sessions = append(up.Slices[0].Sessions[:1], SubscriberSessionInput{DNN: "voice", QCI: 6, ARPPriority: 3})
	got, err = s.Update(ctx, "001010000000002", up)
	if err != nil {
		t.Fatal(err)
	}
	if v := sessionOf(t, got, "voice"); v.QCI != 6 || v.ARPPriority != 3 || v.AMBRDLMbps != 10 {
		t.Errorf("explicit values: %+v", v)
	}
	if d := SessionDefaults(PurposeUt); d.QCI != 9 || d.ARPPriority != 8 {
		t.Errorf("ut defaults: %+v", d)
	}
}

func TestEnsureIMSAccess(t *testing.T) {
	ctx := context.Background()
	s, _ := newTestStore()
	in := basicInput("001010000000001")
	in.Slices = append(in.Slices, SubscriberSliceInput{SST: 1, SD: "000001", Default: true, Sessions: []SubscriberSessionInput{{DNN: "internet"}}})
	if _, err := s.Create(ctx, in); err != nil {
		t.Fatal(err)
	}
	o := IMSAccessOptions{IMSDNN: "ims", DNNs: []string{"ims", "xcap"}, VoiceQCI: []int{1, 2}}
	r := s.EnsureIMSAccess(ctx, "001010000000001", o)
	if r.Result != IMSAccessAdded || !slices.Equal(r.DNNsAdded, []string{"ims", "xcap"}) {
		t.Fatalf("first: %+v", r)
	}
	got, err := s.Get(ctx, "001010000000001")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Slices[0].Sessions) != 1 || len(got.Slices[1].Sessions) != 3 {
		t.Fatalf("sessions not added to the default slice: %+v", got.Slices)
	}
	ims, xcap := sessionOf(t, got, "ims"), sessionOf(t, got, "xcap")
	if ims.QCI != 5 || ims.ARPPriority != 1 || len(ims.PCCRules) != 2 || ims.PCCRules[0].QCI != 1 || ims.PCCRules[1].QCI != 2 ||
		ims.PCCRules[0].GBR.Uplink.Value != 128 || ims.PCCRules[1].MBR.Downlink.Value != 1024 || len(ims.PCCRules[0].Flows) != 0 {
		t.Errorf("ims session: %+v", ims)
	}
	if xcap.QCI != 9 || xcap.ARPPriority != 8 || len(xcap.PCCRules) != 0 {
		t.Errorf("xcap session: %+v", xcap)
	}
	if r := s.EnsureIMSAccess(ctx, "001010000000001", o); r.Result != IMSAccessAlready || len(r.DNNsAdded) != 0 {
		t.Errorf("second: %+v", r)
	}
	// Keys are kept (the update path keeps what isn't sent).
	if k, err := s.Keys(ctx, "001010000000001"); err != nil || k.K != testK || k.OPc != testOPc {
		t.Errorf("keys changed: %v", err)
	}
	// An existing session is never touched.
	in2 := basicInput("001010000000002")
	in2.Slices[0].Sessions = append(in2.Slices[0].Sessions, SubscriberSessionInput{DNN: "ims", QCI: 6, ARPPriority: 4})
	if _, err := s.Create(ctx, in2); err != nil {
		t.Fatal(err)
	}
	r = s.EnsureIMSAccess(ctx, "001010000000002", o)
	got, _ = s.Get(ctx, "001010000000002")
	if r.Result != IMSAccessAdded || !slices.Equal(r.DNNsAdded, []string{"xcap"}) || sessionOf(t, got, "ims").QCI != 6 {
		t.Errorf("existing ims: %+v", r)
	}
	if r := s.EnsureIMSAccess(ctx, "001010000000099", o); r.Result != IMSAccessFailed || r.Detail != "not on this core" {
		t.Errorf("unknown: %+v", r)
	}
	// A full slice fails without writing anything.
	in3 := basicInput("001010000000003")
	in3.Slices[0].Sessions = []SubscriberSessionInput{{DNN: "a"}, {DNN: "b"}, {DNN: "c"}, {DNN: "d"}}
	if _, err := s.Create(ctx, in3); err != nil {
		t.Fatal(err)
	}
	if r := s.EnsureIMSAccess(ctx, "001010000000003", o); r.Result != IMSAccessFailed || !strings.Contains(r.Detail, "limit") ||
		strings.Contains(strings.ToUpper(r.Detail), testK) {
		t.Errorf("full: %+v", r)
	}
}
