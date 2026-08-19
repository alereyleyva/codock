package state

import (
	"context"
	"testing"
	"time"

	"github.com/alereyleyva/codock/internal/domain"
)

func TestPrecommitVolumeClaimsCreatesRandomDurableOwnership(t *testing.T) {
	store := openAcceptedUpStore(t)
	ctx := context.Background()
	now := fixtureTime().Add(time.Minute)
	declarations := []VolumeDeclaration{
		{ComposeKey: "database", Class: domain.VolumeClassEnvironmentOwned},
		{ComposeKey: "cache", Class: domain.VolumeClassEnvironmentOwned},
		{ComposeKey: "shared", Class: domain.VolumeClassExternal},
		{ComposeKey: "source", Class: domain.VolumeClassBindMount},
	}

	claims, err := store.PrecommitVolumeClaims(ctx, "environment-1", declarations, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(claims) != len(declarations) {
		t.Fatalf("claims = %d, want %d", len(claims), len(declarations))
	}
	byKey := claimsByComposeKey(claims)
	if byKey["database"].OwnershipToken == "" || byKey["cache"].OwnershipToken == "" {
		t.Fatal("owned claims omitted ownership tokens")
	}
	if byKey["database"].OwnershipToken == byKey["cache"].OwnershipToken {
		t.Fatal("owned claims reused an ownership token")
	}
	if byKey["shared"].OwnershipToken != "" || byKey["source"].OwnershipToken != "" {
		t.Fatal("non-owned claims received ownership tokens")
	}

	retried, err := store.PrecommitVolumeClaims(ctx, "environment-1", declarations, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	retriedByKey := claimsByComposeKey(retried)
	for key, original := range byKey {
		if retriedByKey[key].ID != original.ID || retriedByKey[key].OwnershipToken != original.OwnershipToken {
			t.Errorf("claim %q changed across retry", key)
		}
	}
}

func TestObserveVolumeClaimClassifiesAmbiguousDataWithoutPromotingIt(t *testing.T) {
	store := openAcceptedUpStore(t)
	ctx := context.Background()
	now := fixtureTime().Add(time.Minute)
	claims, err := store.PrecommitVolumeClaims(ctx, "environment-1", []VolumeDeclaration{
		{ComposeKey: "database", Class: domain.VolumeClassEnvironmentOwned},
		{ComposeKey: "external", Class: domain.VolumeClassExternal},
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	byKey := claimsByComposeKey(claims)

	ambiguous, err := store.ObserveVolumeClaim(ctx, byKey["database"].ID, "payments_database", false, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if ambiguous.Class != domain.VolumeClassAmbiguous || ambiguous.OwnershipToken != "" || ambiguous.DockerVolumeID != "payments_database" {
		t.Fatalf("ambiguous observation = %#v", ambiguous)
	}
	reobserved, err := store.ObserveVolumeClaim(ctx, ambiguous.ID, ambiguous.DockerVolumeID, true, now.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if reobserved.Class != domain.VolumeClassAmbiguous || reobserved.OwnershipToken != "" {
		t.Fatalf("ambiguous claim was promoted = %#v", reobserved)
	}

	external, err := store.ObserveVolumeClaim(ctx, byKey["external"].ID, "payments_external", true, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if external.Class != domain.VolumeClassExternal || external.OwnershipToken != "" {
		t.Fatalf("external observation = %#v", external)
	}
}

func TestPrecommitVolumeClaimsNeverPromotesExternalOrBindData(t *testing.T) {
	store := openAcceptedUpStore(t)
	ctx := context.Background()
	now := fixtureTime().Add(time.Minute)
	first, err := store.PrecommitVolumeClaims(ctx, "environment-1", []VolumeDeclaration{
		{ComposeKey: "external", Class: domain.VolumeClassExternal},
		{ComposeKey: "bind", Class: domain.VolumeClassBindMount},
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.PrecommitVolumeClaims(ctx, "environment-1", []VolumeDeclaration{
		{ComposeKey: "external", Class: domain.VolumeClassEnvironmentOwned},
		{ComposeKey: "bind", Class: domain.VolumeClassEnvironmentOwned},
	}, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	firstByKey := claimsByComposeKey(first)
	for _, claim := range second {
		if claim.Class != firstByKey[claim.ComposeKey].Class || claim.OwnershipToken != "" {
			t.Errorf("claim %q was promoted = %#v", claim.ComposeKey, claim)
		}
	}
}

func TestPlanVolumeDownPreservesByDefaultAndSelectsOnlyObservedOwnedData(t *testing.T) {
	store := openAcceptedUpStore(t)
	ctx := context.Background()
	now := fixtureTime().Add(time.Minute)
	claims, err := store.PrecommitVolumeClaims(ctx, "environment-1", []VolumeDeclaration{
		{ComposeKey: "owned", Class: domain.VolumeClassEnvironmentOwned},
		{ComposeKey: "unobserved", Class: domain.VolumeClassEnvironmentOwned},
		{ComposeKey: "ambiguous", Class: domain.VolumeClassAmbiguous},
		{ComposeKey: "external", Class: domain.VolumeClassExternal},
		{ComposeKey: "bind", Class: domain.VolumeClassBindMount},
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	owned := claimsByComposeKey(claims)["owned"]
	if _, err := store.ObserveVolumeClaim(ctx, owned.ID, "payments_owned", true, now); err != nil {
		t.Fatal(err)
	}

	preservePlan, err := store.PlanVolumeDown(ctx, "environment-1", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(preservePlan.DeleteEligible) != 0 || len(preservePlan.Preserved) != 5 {
		t.Fatalf("default plan = %#v", preservePlan)
	}
	deletePlan, err := store.PlanVolumeDown(ctx, "environment-1", true)
	if err != nil {
		t.Fatal(err)
	}
	if len(deletePlan.DeleteEligible) != 1 || deletePlan.DeleteEligible[0].ComposeKey != "owned" || len(deletePlan.Preserved) != 4 {
		t.Fatalf("delete plan = %#v", deletePlan)
	}
}

func claimsByComposeKey(claims []domain.VolumeClaim) map[string]domain.VolumeClaim {
	indexed := make(map[string]domain.VolumeClaim, len(claims))
	for _, claim := range claims {
		indexed[claim.ComposeKey] = claim
	}
	return indexed
}
