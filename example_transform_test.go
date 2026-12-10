package streamgo

import "fmt"

func ExampleMap() {
	src := NewStreamController[int]()
	_ = src.Add(1)
	_ = src.Add(2)
	_ = src.Close()

	labels := Map(src.Stream(), func(v int) string {
		return fmt.Sprintf("#%d", v)
	})

	for value, err := range labels.All() {
		if err != nil {
			continue
		}
		fmt.Println(value)
	}

	// Output:
	// #1
	// #2
}

func ExampleTake() {
	src := NewStreamController[int]()
	for i := 1; i <= 5; i++ {
		_ = src.Add(i)
	}
	_ = src.Close()

	for value, err := range Take(src.Stream(), 2).All() {
		if err != nil {
			continue
		}
		fmt.Println(value)
	}

	// Output:
	// 1
	// 2
}

func ExampleDistinct() {
	src := NewStreamController[int]()
	for _, v := range []int{1, 1, 2, 2, 1} {
		_ = src.Add(v)
	}
	_ = src.Close()

	for value, err := range Distinct(src.Stream()).All() {
		if err != nil {
			continue
		}
		fmt.Println(value)
	}

	// Output:
	// 1
	// 2
	// 1
}
