package common

import (
	"errors"
	"strconv"
	"strings"
)

type GameSpyCommand struct {
	Command      string
	CommandValue string
	OtherValues  map[string]string
}

var (
	ErrInvalidGameSpyCommand = errors.New("invalid GameSpy command received")
	ErrNoGameStatsDataLength = errors.New("no data length found in GameStats message")
)

func parseGameSpyMessage(msg string, gameStats bool) ([]GameSpyCommand, error) {
	finalIdx := strings.Index(msg, `\final\`)
	if finalIdx == -1 {
		return nil, ErrInvalidGameSpyCommand
	}

	commands := make([]GameSpyCommand, 0, 1)
	for len(msg) > 0 && msg[0] == '\\' && finalIdx != -1 {
		foundCommand := false
		g := GameSpyCommand{
			OtherValues: make(map[string]string, 8),
		}

		for len(msg) > 0 && msg[0] == '\\' {
			relKeyEnd := strings.IndexByte(msg[1:], '\\')
			if relKeyEnd < 1 {
				return nil, ErrInvalidGameSpyCommand
			}

			key := msg[1 : relKeyEnd+1]
			value := ""
			msg = msg[relKeyEnd+2:]

			if key == "final" {
				// We are done.
				break
			}

			if gameStats && key == "data" {
				lenStr := g.OtherValues["length"]
				if lenStr == "" {
					return nil, ErrNoGameStatsDataLength
				}

				dataLength, err := strconv.Atoi(lenStr)
				if err != nil {
					return nil, err
				}

				if len(msg) < dataLength+1 {
					return nil, ErrInvalidGameSpyCommand
				}

				value = msg[:dataLength]
				msg = msg[dataLength:]
				if msg[0] == '\\' {
					msg = msg[1:]
				}
			} else if nextSlash := strings.IndexByte(msg, '\\'); nextSlash != -1 {
				if nextSlash > 0 {
					value = msg[:nextSlash]
					msg = msg[nextSlash:]
				}
			} else {
				// We have most likely reached the end of the line.
				// However, we do not want to exit out without parsing the final key.
				value = msg
			}

			if !foundCommand {
				g.Command = key
				g.CommandValue = value
				foundCommand = true
			} else {
				g.OtherValues[key] = value
			}
		}

		commands = append(commands, g)
		if len(msg) > 0 {
			finalIdx = strings.Index(msg, `\final\`)
		} else {
			finalIdx = -1
		}
	}

	return commands, nil
}

func ParseGameSpyMessage(msg string) ([]GameSpyCommand, error) {
	return parseGameSpyMessage(msg, false)
}

func ParseGameStatsMessage(msg string) ([]GameSpyCommand, error) {
	return parseGameSpyMessage(msg, true)
}

func CreateGameSpyMessage(command GameSpyCommand) string {
	size := len(`\final\`)
	if command.Command != "" {
		size += 2 + len(command.Command) + len(command.CommandValue)
	}
	for k, v := range command.OtherValues {
		size += 2 + len(k) + len(v)
	}

	var b strings.Builder
	b.Grow(size)

	if command.Command != "" {
		b.WriteByte('\\')
		b.WriteString(command.Command)
		b.WriteByte('\\')
		b.WriteString(command.CommandValue)
	}

	hasEndData := false
	endData := ""
	isGetPDR := command.Command == "getpdr"
	for k, v := range command.OtherValues {
		if isGetPDR && k == "data" {
			hasEndData = true
			endData = v
			continue
		}
		b.WriteByte('\\')
		b.WriteString(k)
		b.WriteByte('\\')
		b.WriteString(v)
	}

	if hasEndData {
		b.WriteString(`\data\`)
		b.WriteString(endData)
	}

	b.WriteString(`\final\`)
	return b.String()
}
