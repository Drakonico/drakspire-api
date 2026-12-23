package logging_test

import (
	"fmt"
	"log/slog"

	"github.com/drakonico/drakspire-api/internal/logging"
)

func ExampleParseLevel() {
	level, err := logging.ParseLevel("warn")
	if err != nil {
		panic(err)
	}
	fmt.Println(level == slog.LevelWarn)
	// Output: true
}
