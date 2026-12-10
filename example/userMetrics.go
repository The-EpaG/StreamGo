// Command example demonstrates the StreamGo API with a few small programs.
package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	streamgo "github.com/The-EpaG/StreamGo"
)

type UserMetric struct {
	UserID string
	Value  float64
	Event  string
}

func main() {
	fmt.Println("--- StreamGo example ---")

	singleSubscriptionExample()
	broadcastExample()
	iteratorExample()
}

func singleSubscriptionExample() {
	fmt.Println("\n--- single-subscription stream ---")

	controller := streamgo.NewStreamController[UserMetric]()
	stream := controller.Stream()

	// Events added before Listen are buffered by a single-subscription stream.
	_ = controller.Add(UserMetric{UserID: "A101", Value: 5.4, Event: "Login"})
	_ = controller.Add(UserMetric{UserID: "B202", Value: 12.1, Event: "Logout"})

	if _, err := stream.ListenFuncs(
		func(metric UserMetric) {
			fmt.Printf("  metric: %-8s user=%s value=%.1f\n", metric.Event, metric.UserID, metric.Value)
		},
		func(err error) {
			fmt.Printf("  error: %v\n", err)
		},
	); err != nil {
		fmt.Printf("  listen: %v\n", err)
		return
	}

	_ = controller.Add(UserMetric{UserID: "C303", Value: 7.0, Event: "Purchase"})
	_ = controller.AddError(errors.New("sample error"))

	_ = controller.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := controller.Wait(ctx); err != nil {
		fmt.Printf("  wait: %v\n", err)
	}
}

func broadcastExample() {
	fmt.Println("\n--- broadcast stream ---")

	controller := streamgo.NewBroadcastController[int]()
	stream := controller.Stream()

	if _, err := stream.ListenFuncs(func(value int) {
		fmt.Printf("  listener A: %d\n", value)
	}, nil); err != nil {
		fmt.Printf("  listen A: %v\n", err)
		return
	}
	if _, err := stream.ListenFuncs(func(value int) {
		fmt.Printf("  listener B: %d\n", value)
	}, nil); err != nil {
		fmt.Printf("  listen B: %v\n", err)
		return
	}

	for i := 1; i <= 3; i++ {
		_ = controller.Add(i)
	}
	_ = controller.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := controller.Wait(ctx); err != nil {
		fmt.Printf("  wait: %v\n", err)
	}
}

func iteratorExample() {
	fmt.Println("\n--- iterator ---")

	// A single-subscription stream buffers events until the iterator listens.
	controller := streamgo.NewStreamController[string]()
	_ = controller.Add("alpha")
	_ = controller.Add("beta")
	_ = controller.Close()

	for value, err := range controller.Stream().All() {
		if err != nil {
			fmt.Printf("  iterator error: %v\n", err)
			continue
		}
		fmt.Printf("  iterator value: %s\n", value)
	}
}
