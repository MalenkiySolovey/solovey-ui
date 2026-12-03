package update

import (
	"testing"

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
