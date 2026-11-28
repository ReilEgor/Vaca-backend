// Package stateclient registers a scraper in the StateService.
package stateclient

import (
	"context"
	"fmt"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	outPkg "github.com/ReilEgor/Vaca/pkg"
	taskstate "github.com/ReilEgor/Vaca/services/StateService/api/proto/gen/task_state"
)

// Register announces the source, so the coordinator sends it tasks.
func Register(ctx context.Context, address string, source outPkg.Source) (err error) {
	conn, err := grpc.NewClient(address, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return fmt.Errorf("connect to the state service: %w", err)
	}
	defer func() {
		if closeErr := conn.Close(); closeErr != nil && err == nil {
			err = fmt.Errorf("close the state service connection: %w", closeErr)
		}
	}()

	_, err = taskstate.NewTaskStateServiceClient(conn).Register(ctx, &taskstate.RegisterRequest{
		Source: &taskstate.Source{
			Id: source.ID.String(), Name: source.Name, Url: source.URL, IsActive: source.IsActive,
		},
	})
	if err != nil {
		return fmt.Errorf("register source: %w", err)
	}
	return nil
}
