package maintenance

import (
	dbsqlite "github.com/AviaryDevs/solovey-backend/storage/sqlite"
	logger "github.com/AviaryDevs/solovey-ui/logger"
)

type WALCheckpointJob struct{}

func NewWALCheckpointJob() *WALCheckpointJob {
	return &WALCheckpointJob{}
}

func (s *WALCheckpointJob) Run() {
	db := dbsqlite.DB()
	if db == nil {
		return
	}
	if err := db.Exec("PRAGMA wal_checkpoint(FULL)").Error; err != nil {
		logger.Error("Error checkpointing WAL: ", err.Error())
	}
}
