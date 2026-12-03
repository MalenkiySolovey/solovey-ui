package update

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/MalenkiySolovey/solovey-ui/componenthost/installstate"
	"github.com/MalenkiySolovey/solovey-ui/database/model"
	"github.com/MalenkiySolovey/solovey-ui/database/schema"
	"github.com/MalenkiySolovey/solovey-ui/internal/release"
)

func TestTransitionReadsSeparateSignedChannelPaths(t *testing.T) {
	manager := newSharedLifecycle()
	if len(manager.sources) != 2 {
		t.Fatal("expected two signed channels")
	}
	for _, channel := range []release.Channel{release.ChannelMain, release.ChannelBeta} {
		source := manager.sources[channel]
		if source.ID != "solovey-production-"+string(channel) || source.Origin != "https://github.com" ||
			source.ExpectedProvenance != "github-actions" || len(source.RedirectOrigins) != 1 ||
			source.RedirectOrigins[0] != "https://release-assets.githubusercontent.com" ||
			source.ManifestPath != "/AviaryDevs/solovey-ui/releases/download/channel-"+string(channel)+"-v2/solovey-ui-release.json" {
			t.Fatalf("unexpected signed update source for %s: %+v", channel, source)
		}
		if _, err := source.Validate(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestTransitionFullRetainsRealComponentsAndLegacyInventory(t *testing.T) {
	for _, tc := range []struct {
		name, namespace, missing string
	}{
		{"canonical v2", "canonical", ""},
		{"real component absent", "canonical", "telegram"},
		{"legacy v2", "legacy", "panel-update-ui"},
		{"mixed v2", "mixed", "panel-update-ui"},
		{"legacy v1", "v1", "panel-update-ui"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var fixture lifecycleFixture
			if tc.namespace == "v1" {
				fixture = newLifecycleFixture(t)
			} else {
				fixture, _ = providerTransitionFixture(t)
				fixture.manager.coreProvider = updateTestCoreProvider(t, "shtorm-extended")
			}
			inventory := []byte(`{"version":1,"profile":"full","components":[{"id":"panel-update-ui","delivery":"in-process","installed":true},{"id":"telegram","delivery":"in-process","installed":true}]}`)
			if err := os.WriteFile(installstate.DefaultPath(), inventory, 0600); err != nil {
				t.Fatal(err)
			}
			manifest := fixture.verified.Manifest
			for i, source := range manifest.CoreProviders {
				if tc.namespace == "canonical" || tc.namespace == "mixed" && source.ID == "sing-box" {
					source.SourceRepository = strings.Replace(source.SourceRepository, "/MalenkiySolovey/", "/AviaryDevs/", 1)
					source.Module = strings.TrimPrefix(source.SourceRepository, "https://")
					manifest.CoreProviders[i] = source
				}
			}
			catalog := release.Artifact{Name: "solovey-ui-components.tar.gz", Role: "component-catalog", Platform: "any", Arch: "any",
				MediaType: "application/gzip", Size: 80, SHA256: lifecycleDigest("catalog"), Provenance: "test"}
			manifest.Artifacts = append(manifest.Artifacts, catalog)
			if tc.missing != "telegram" {
				manifest.Components = []release.Component{{ID: "telegram", Version: "1.0.0", ArtifactSHA256: catalog.SHA256,
					MinimumCoreSchema: schema.CurrentCoreVersion, MaximumCoreSchema: schema.CurrentCoreVersion}}
			}
			_, raw, trust, err := verifyArtifactFixture(manifest, fixture.manager.now())
			if err != nil {
				t.Fatal(err)
			}
			fixture.manager.fetcher, fixture.manager.trust = lifecycleReleaseClient{raw: raw}, trust
			checked, err := fixture.manager.Check(t.Context(), release.ChannelMain)
			if tc.missing == "" {
				if err != nil || checked.SigningStatus != "VERIFIED" || len(checked.ArtifactTrust) != 1 ||
					checked.ArtifactTrust[0].CoreProvider.ID != "shtorm-extended" || len(checked.ComponentTrust) != 1 ||
					checked.ComponentTrust[0].Component.ID != "telegram" {
					t.Fatalf("canonical Full update lost signed provider or component trust: %v", err)
				}
			} else {
				if err == nil || !strings.Contains(err.Error(), "installed component "+tc.missing+" is absent") || len(checked.ArtifactTrust) != 0 {
					t.Fatalf("expected rejection for missing %s, got %v", tc.missing, err)
				}
				var rows int64
				if err := fixture.db.Model(&model.UpdateReleaseState{}).Count(&rows).Error; err != nil || rows != 0 {
					t.Fatalf("failed check persisted authority: %d %v", rows, err)
				}
			}
			stored, err := os.ReadFile(installstate.DefaultPath())
			if err != nil || !bytes.Equal(stored, inventory) || fixture.provider.stageCalls != 0 {
				t.Fatalf("discovery changed installed state: %v", err)
			}
		})
	}
}
