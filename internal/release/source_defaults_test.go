package release

import (
	"strings"
	"testing"

	providerfixture "github.com/MalenkiySolovey/solovey-ui/testsupport/coreprovider"
)

func TestProductionSourcesPreserveChannelAndOriginPolicy(t *testing.T) {
	sources := ProductionSources()
	if len(sources) != 2 {
		t.Fatalf("expected the main and beta channels, got %v", sources)
	}
	for _, channel := range []Channel{ChannelMain, ChannelBeta} {
		source := sources[channel]
		if source.ID != "solovey-production-"+string(channel) || source.ExpectedProvenance != "github-actions" ||
			source.ManifestPath != "/"+productionRepository+"/releases/download/channel-"+string(channel)+"/solovey-ui-release.json" {
			t.Fatalf("unexpected %s source: %+v", channel, source)
		}
		origin, err := source.Validate()
		if err != nil || origin.String() != "https://github.com" ||
			len(source.RedirectOrigins) != 1 || source.RedirectOrigins[0] != "https://release-assets.githubusercontent.com" {
			t.Fatalf("unexpected %s origin policy: %+v (%v)", channel, source, err)
		}
	}
}

func TestCoreProviderSourceAcceptsOnlyItsCanonicalAndHistoricalCopies(t *testing.T) {
	for _, tc := range []struct{ id, canonical, historic, other string }{
		{"sing-box", officialCoreCopy, legacyOfficialCoreCopy, extendedCoreCopy},
		{"shtorm-extended", extendedCoreCopy, legacyExtendedCoreCopy, officialCoreCopy},
	} {
		t.Run(tc.id, func(t *testing.T) {
			source := providerfixture.Identity(t, tc.id).Source
			for _, repository := range []string{tc.canonical, tc.historic} {
				source.SourceRepository = repository
				source.Module = strings.TrimPrefix(repository, "https://")
				if err := ValidateCoreProviderSource(source); err != nil {
					t.Fatalf("rejected supported copy %s: %v", repository, err)
				}
			}
			for _, repository := range []string{tc.other, tc.canonical + "/", strings.Replace(tc.canonical, "github.com", "github.example", 1)} {
				source.SourceRepository = repository
				source.Module = strings.TrimPrefix(repository, "https://")
				if err := ValidateCoreProviderSource(source); err == nil {
					t.Fatalf("accepted unrecognized copy %s", repository)
				}
			}
			source.SourceRepository = tc.canonical
			source.Module = strings.TrimPrefix(tc.other, "https://")
			if err := ValidateCoreProviderSource(source); err == nil {
				t.Fatal("accepted contradictory module and source identities")
			}
		})
	}
}
