package service

import canonical "github.com/AviaryDevs/solovey-backend/audit/store"

func AuditDroppedTotal() uint64 { return canonical.DroppedTotal() }
