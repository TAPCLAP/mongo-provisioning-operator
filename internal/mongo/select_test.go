package mongo

import (
	"testing"

	mongov1alpha1 "github.com/tapclap/mongo-provisioning-operator/api/v1alpha1"
)

func TestProbeFromHelloMongos(t *testing.T) {
	probe := probeFromHello(helloResult{Msg: "isdbgrid", IsWritablePrimary: true})
	if !probe.Mongos || probe.WritablePrimary {
		t.Fatalf("mongos probe = %+v", probe)
	}
	if probe.Message == "" {
		t.Fatal("mongos probe has no message")
	}
}

func TestProbeFromHelloLegacyMaster(t *testing.T) {
	probe := probeFromHello(helloResult{IsMaster: true})
	if !probe.WritablePrimary || !probe.Reachable {
		t.Fatalf("legacy master probe = %+v", probe)
	}
}

func TestSelect(t *testing.T) {
	standalone := &mongov1alpha1.MongoCluster{Spec: mongov1alpha1.MongoClusterSpec{
		Members: []mongov1alpha1.MongoMember{{Name: "only", Host: "mongo.internal"}},
	}}
	got := Select(standalone, map[string]Probe{
		"only": {Reachable: true, WritablePrimary: true},
	})
	if got.Primary == nil || got.Primary.Name != "only" || got.NoPrimary || got.SplitBrain || got.Mongos {
		t.Fatalf("standalone selection = %+v", got)
	}

	replica := &mongov1alpha1.MongoCluster{Spec: mongov1alpha1.MongoClusterSpec{
		ReplicaSet: "rs0",
		Members: []mongov1alpha1.MongoMember{
			{Name: "a", Host: "a.internal"},
			{Name: "b", Host: "b.internal"},
			{Name: "arb", Host: "arb.internal"},
		},
	}}
	got = Select(replica, map[string]Probe{
		"a":   {Reachable: true, WritablePrimary: true, SetName: "rs0"},
		"b":   {Reachable: true, Secondary: true, SetName: "rs0"},
		"arb": {Reachable: true, Arbiter: true, WritablePrimary: false, SetName: "rs0"},
	})
	if got.Primary == nil || got.Primary.Name != "a" {
		t.Fatalf("replica selection = %+v", got)
	}

	got = Select(replica, map[string]Probe{
		"a": {Reachable: true, WritablePrimary: true, SetName: "rs0"},
		"b": {Reachable: true, WritablePrimary: true, SetName: "rs0"},
	})
	if !got.SplitBrain || !got.NoPrimary || got.Primary != nil {
		t.Fatalf("split brain selection = %+v", got)
	}

	got = Select(standalone, map[string]Probe{
		"only": {Reachable: true, Mongos: true, Message: "mongos is not supported"},
	})
	if !got.Mongos || !got.NoPrimary || got.Primary != nil {
		t.Fatalf("mongos selection = %+v", got)
	}

	got = Select(standalone, map[string]Probe{
		"only": {Reachable: true, WritablePrimary: true, SetName: "rs0"},
	})
	if !got.NoPrimary || got.Primary != nil {
		t.Fatalf("standalone with setName selection = %+v", got)
	}
}
