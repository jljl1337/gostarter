package queue

import (
	"context"
	"errors"
)

type Controller struct {
	service *Service
}

func NewController(service *Service) *Controller {
	return &Controller{
		service: service,
	}
}

func (c *Controller) Name() string {
	return "queue"
}

func (c *Controller) Start(ctx context.Context) error {
	return c.service.start(ctx)
}

func (c *Controller) Ready(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !c.service.isRunning() {
		return errors.New("queue service is not running")
	}
	return nil
}

func (c *Controller) Stop(ctx context.Context) error {
	return c.service.stop(ctx)
}
