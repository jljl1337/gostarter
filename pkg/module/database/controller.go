package database

import "context"

type Controller struct {
	service *Service
}

func NewController(service *Service) *Controller {
	return &Controller{
		service: service,
	}
}

func (c *Controller) Name() string {
	return "database"
}

func (c *Controller) Start(ctx context.Context) error {
	return c.service.pingAll(ctx)
}

func (c *Controller) Ready(ctx context.Context) error {
	return c.service.pingAll(ctx)
}

func (c *Controller) Stop(ctx context.Context) error {
	return c.service.closeAll(ctx)
}
