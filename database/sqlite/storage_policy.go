package sqlite

import (
	canonical "github.com/AviaryDevs/solovey-backend/storage/bootstrap"
	configidentity "github.com/AviaryDevs/solovey-ui/config/identity"
	configstorage "github.com/AviaryDevs/solovey-ui/config/storage"
	"github.com/AviaryDevs/solovey-ui/config/versionpolicy"
	dbschema "github.com/AviaryDevs/solovey-ui/database/schema"
	"github.com/AviaryDevs/solovey-ui/logger"
)

func storageInitializer() canonical.Initializer {
	return canonical.Initializer{
		DataDirectory:      configstorage.GetDBFolderPath(),
		DatabasePath:       configstorage.GetDBPath(),
		ApplicationVersion: configidentity.GetVersion(),
		CoreSchemaVersion:  dbschema.CurrentCoreVersion,
		CompareVersions:    versionpolicy.CompareVersions,
		Warning:            logger.Warning,
		Warningf:           logger.Warningf,
		Infof:              logger.Infof,
	}
}
