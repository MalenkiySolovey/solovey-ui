package service

import (
	dbhooks "github.com/AviaryDevs/solovey-backend/storage/hooks"
)

func init() {
	dbhooks.RegisterImportPostOpenHook("service.restore_post_open", runRestoreImportServicePostOpenActions)
}
