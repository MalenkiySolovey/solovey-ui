package api

import "github.com/AviaryDevs/solovey-backend/componentroutes"

func (a *ApiService) componentOwners() ([]componentroutes.OwnerAvailability, error) {
	if a.Components == nil {
		return nil, componentroutes.ErrUnavailable
	}
	return a.Components.Owners()
}
