package release

// ProductionSources returns the signed update endpoints embedded in this
// release. The source projection is only read during development.
func ProductionSources() map[Channel]Source {
	sources := make(map[Channel]Source, 2)
	for _, channel := range []Channel{ChannelMain, ChannelBeta} {
		name := string(channel)
		sources[channel] = Source{
			ID:                 "solovey-production-" + name,
			Origin:             "https://github.com",
			ManifestPath:       "/" + productionRepository + "/releases/download/channel-" + name + productionChannelSuffix + "/solovey-ui-release.json",
			ExpectedProvenance: "github-actions",
			RedirectOrigins:    []string{"https://release-assets.githubusercontent.com"},
		}
	}
	return sources
}
