package logging

import (
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/logrusorgru/aurora/v3"
)

var (
	logDir   = "./logs"
	logLevel atomic.Int32
)

func SetLevel(level int) {
	logLevel.Store(int32(level))
}

// IsLevelEnabled reports whether logs at level (1=Notice, 2=Error, 3=Warn, 4=Info)
// will be emitted, allowing callers to skip expensive argument formatting.
func IsLevelEnabled(level int) bool {
	return logLevel.Load() >= int32(level)
}

func SetOutput(output string) error {
	switch output {
	case "None":
		log.SetOutput(io.Discard)
	case "StdOut":
		log.SetOutput(os.Stdout)
	case "StdOutAndFile":
		if err := os.MkdirAll(logDir, 0700); err != nil {
			return err
		}

		time := time.Now()
		logFilePath := time.Format(logDir + "/2006-01-02-15-04-05.log")

		file, err := os.OpenFile(logFilePath, os.O_WRONLY|os.O_CREATE, 0400)
		if err != nil {
			return err
		}

		log.SetOutput(io.MultiWriter(os.Stdout, file))
	default:
		return errors.New("invalid output value provided")
	}

	return nil
}

func formatArgs(arguments []any) string {
	var b strings.Builder
	for _, argument := range arguments {
		_, _ = fmt.Fprint(&b, argument)
		b.WriteByte(' ')
	}
	return b.String()
}

func Notice(module string, arguments ...any) {
	if logLevel.Load() < 1 {
		return
	}

	log.Printf(aurora.BrightGreen("N[%s]").String()+": %s", module, formatArgs(arguments))
}

func Error(module string, arguments ...any) {
	if logLevel.Load() < 2 {
		return
	}

	log.Printf(aurora.BrightRed("E[%s]").String()+": %s", module, formatArgs(arguments))
}

func Warn(module string, arguments ...any) {
	if logLevel.Load() < 3 {
		return
	}

	log.Printf(aurora.BrightYellow("W[%s]").String()+": %s", module, formatArgs(arguments))
}

func Info(module string, arguments ...any) {
	if logLevel.Load() < 4 {
		return
	}

	log.Printf(aurora.BrightCyan("I[%s]").String()+": %s", module, formatArgs(arguments))
}
