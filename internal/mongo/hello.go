package mongo

import (
	"context"

	"go.mongodb.org/mongo-driver/bson"

	mongov1alpha1 "github.com/tapclap/mongo-provisioning-operator/api/v1alpha1"
)

// Probe is the result of a hello command on one member.
type Probe struct {
	Reachable       bool
	WritablePrimary bool
	Secondary       bool
	Arbiter         bool
	SetName         string
	Mongos          bool
	Message         string
}

// Selection is the primary choice for one probe pass.
type Selection struct {
	Primary    *mongov1alpha1.MongoMember
	NoPrimary  bool
	SplitBrain bool
	Mongos     bool
	Probes     map[string]Probe
}

type helloResult struct {
	IsWritablePrimary bool   `bson:"isWritablePrimary"`
	IsMaster          bool   `bson:"ismaster"`
	Secondary         bool   `bson:"secondary"`
	ArbiterOnly       bool   `bson:"arbiterOnly"`
	SetName           string `bson:"setName"`
	Msg               string `bson:"msg"`
}

// Probe runs hello against the connected member.
func (c *driverClient) Probe(ctx context.Context) (Probe, error) {
	var result helloResult
	if err := c.run(ctx, bson.D{{Key: "hello", Value: 1}}, &result); err != nil {
		return Probe{Message: err.Error()}, err
	}
	return probeFromHello(result), nil
}

func probeFromHello(result helloResult) Probe {
	probe := Probe{
		Reachable:       true,
		WritablePrimary: result.IsWritablePrimary || result.IsMaster,
		Secondary:       result.Secondary,
		Arbiter:         result.ArbiterOnly,
		SetName:         result.SetName,
		Mongos:          result.Msg == "isdbgrid",
	}
	if probe.Mongos {
		probe.WritablePrimary = false
		probe.Message = "mongos is not supported"
	}
	return probe
}

// Select chooses the single writable primary.
// An empty replicaSet accepts only a standalone hello. A set name accepts only members of that set.
func Select(cluster *mongov1alpha1.MongoCluster, probes map[string]Probe) Selection {
	selection := Selection{Probes: probes}
	if cluster == nil {
		selection.NoPrimary = true
		return selection
	}
	var candidates []mongov1alpha1.MongoMember
	for _, member := range cluster.Spec.Members {
		probe := probes[member.Name]
		if probe.Mongos {
			selection.Mongos = true
		}
		if !candidate(cluster.Spec.ReplicaSet, probe) {
			continue
		}
		copied := member
		candidates = append(candidates, copied)
	}
	if selection.Mongos {
		selection.NoPrimary = true
		return selection
	}
	switch len(candidates) {
	case 0:
		selection.NoPrimary = true
	case 1:
		selection.Primary = &candidates[0]
	default:
		selection.SplitBrain = true
		selection.NoPrimary = true
	}
	return selection
}

func candidate(replicaSet string, probe Probe) bool {
	if !probe.Reachable || !probe.WritablePrimary || probe.Arbiter || probe.Mongos {
		return false
	}
	if replicaSet == "" {
		return probe.SetName == ""
	}
	return probe.SetName == replicaSet
}

// MemberStatus copies probes into status order.
func MemberStatus(cluster *mongov1alpha1.MongoCluster, selection Selection) []mongov1alpha1.MemberStatus {
	if cluster == nil {
		return nil
	}
	out := make([]mongov1alpha1.MemberStatus, 0, len(cluster.Spec.Members))
	for _, member := range cluster.Spec.Members {
		probe := selection.Probes[member.Name]
		out = append(out, mongov1alpha1.MemberStatus{
			Name:            member.Name,
			Reachable:       probe.Reachable,
			WritablePrimary: probe.WritablePrimary,
			Secondary:       probe.Secondary,
			Arbiter:         probe.Arbiter,
			SetName:         probe.SetName,
			Mongos:          probe.Mongos,
			Message:         probe.Message,
		})
	}
	return out
}
