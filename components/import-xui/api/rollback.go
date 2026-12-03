//go:build !minimal

package importxui

import (
	dbimport "github.com/AviaryDevs/solovey-ui/components/import-xui/database"
	configstorage "github.com/AviaryDevs/solovey-ui/config/storage"

	"github.com/gin-gonic/gin"
)

func xuiRollbackBackupPath(c *gin.Context) string {
	backupPath := c.PostForm("backup")
	if backupPath == "" {
		backupPath = c.Query("backup")
	}
	return backupPath
}

func resolveRollbackPath(reference string) (string, error) {
	return dbimport.ResolveRollbackBackupPath(reference, configstorage.GetDBPath())
}
