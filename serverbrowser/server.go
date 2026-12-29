package serverbrowser

import (
	"encoding/binary"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"wwfc/common"
	"wwfc/logging"
	"wwfc/qr2"

	"github.com/logrusorgru/aurora/v3"
)

var (
	outputBufPool = sync.Pool{
		New: func() any {
			b := make([]byte, 0, 2048)
			return &b
		},
	}
	encBufPool = sync.Pool{
		New: func() any {
			b := make([]byte, 0, 2048)
			return &b
		},
	}
)

const (
	// Server flags
	UnsolicitedUDPFlag         = 1 << 0 // 0x01 / 1
	PrivateIPFlag              = 1 << 1 // 0x02 / 2
	ConnectNegotiateFlag       = 1 << 2 // 0x04 / 4
	ICMPIPFlag                 = 1 << 3 // 0x08 / 8
	NonstandardPortFlag        = 1 << 4 // 0x10 / 16
	NonstandardPrivatePortFlag = 1 << 5 // 0x20 / 32
	HasKeysFlag                = 1 << 6 // 0x40 / 64
	HasFullRulesFlag           = 1 << 7 // 0x80 / 128

	// Key Type list
	KeyTypeString = 0x00
	KeyTypeByte   = 0x01
	KeyTypeShort  = 0x02

	// Options for ServerListRequest
	SendFieldsForAllOption  = 1 << 0 // 0x01 / 1
	NoServerListOption      = 1 << 1 // 0x02 / 2
	PushUpdatesOption       = 1 << 2 // 0x04 / 4
	AlternateSourceIPOption = 1 << 3 // 0x08 / 8
	SendGroupsOption        = 1 << 5 // 0x20 / 32
	NoListCacheOption       = 1 << 6 // 0x40 / 64
	LimitResultCountOption  = 1 << 7 // 0x80 / 128
)

var (
	ErrIndexOutOfBoundsError = errors.New("index is out of bounds")
)

func popString(buffer []byte, index int) (string, int, error) {
	if index < 0 || index >= len(buffer) {
		return "", 0, ErrIndexOutOfBoundsError
	}

	str, err := common.GetString(buffer[index:])

	if err != nil {
		return "", 0, err
	}

	return str, index + len(str) + 1, nil
}

func popBytes(buffer []byte, index int, size int) ([]byte, int, error) {
	bufferLen := len(buffer)

	if index < 0 || index >= bufferLen {
		return nil, 0, ErrIndexOutOfBoundsError
	}
	if size < 0 || index+size > bufferLen {
		return nil, 0, ErrIndexOutOfBoundsError
	}

	return buffer[index : index+size], index + size, nil
}

func popUint32(buffer []byte, index int) (uint32, int, error) {
	if index < 0 || index+4 > len(buffer) {
		return 0, 0, ErrIndexOutOfBoundsError
	}

	return binary.BigEndian.Uint32(buffer[index:]), index + 4, nil
}

var regexSelfLookup = regexp.MustCompile(`^dwc_pid ?= ?(\d{1,10})$`)

func handleServerListRequest(moduleName string, connIndex uint64, address string, buffer []byte) {
	index := 9
	queryGame, index, err := popString(buffer, index)
	if err != nil {
		logging.Error(moduleName, "Invalid queryGame")
		return
	}

	gameName, index, err := popString(buffer, index)
	if err != nil {
		logging.Error(moduleName, "Invalid gameName")

		return
	}
	challenge, index, err := popBytes(buffer, index, 8)
	if err != nil {
		logging.Error(moduleName, "Invalid challenge")
		return
	}

	filter, index, err := popString(buffer, index)
	if err != nil {
		logging.Error(moduleName, "Invalid filter")
		return
	}

	fields, index, err := popString(buffer, index)
	if err != nil {
		logging.Error(moduleName, "Invalid fields")
		return
	}

	options, _, err := popUint32(buffer, index)
	if err != nil {
		logging.Error(moduleName, "Invalid options")
		return
	}

	if logging.IsLevelEnabled(4) {
		logging.Info(moduleName, "Server list:", aurora.Cyan(queryGame), "/", aurora.Cyan(filter[:min(len(filter), 200)]))
	}

	gameInfo := common.GetGameInfoByName(gameName)
	if gameInfo == nil {
		// Game doesn't exist in the game list.
		return
	}

	callerIPInt, callerPort := common.IPFormatToInt(address)
	outPtr := outputBufPool.Get().(*[]byte)
	output := (*outPtr)[:0]
	defer func() {
		// Prevent oversized outliers from pinning memory in the pool.
		if cap(output) <= 64*1024 {
			*outPtr = output[:0]
			outputBufPool.Put(outPtr)
		}
	}()
	output = append(output, byte(callerIPInt>>24), byte(callerIPInt>>16), byte(callerIPInt>>8), byte(callerIPInt))

	var fieldList []string
	if options&NoServerListOption == 0 {
		for _, field := range strings.Split(fields, "\\") {
			if len(field) == 0 || field == " " {
				continue
			}

			// Skip private fields
			if field == "publicip" || field == "publicport" || strings.HasPrefix(field, "localip") || field == "localport" {
				continue
			}

			fieldList = append(fieldList, field)
		}
	} else {
		filter = ""
	}

	// The client's port
	output = binary.BigEndian.AppendUint16(output, callerPort)

	output = append(output, byte(len(fieldList)))
	for _, field := range fieldList {
		output = append(output, 0x00)     // Key type (0 = string, 1 = byte, 2 = short)
		output = append(output, field...) // String
		output = append(output, 0x00)     // String terminator
	}
	output = append(output, 0x00) // Zero length string to end the list

	callerPublicIP := strconv.FormatInt(int64(callerIPInt), 10)

	var flagsBuf [32]byte
	appendServer := func(server map[string]string) {
		var flags byte
		fb := flagsBuf[:0]

		// Server will always have keys
		flags |= HasKeysFlag

		var natneg string
		var exists bool
		if natneg, exists = server["natneg"]; exists && natneg != "0" {
			flags |= ConnectNegotiateFlag
		}

		var publicip string
		if publicip, exists = server["publicip"]; !exists {
			logging.Error(moduleName, "Server exists without public IP")
			return
		}

		if publicip == callerPublicIP || server["+gppublicip"] == callerPublicIP {
			// Use the real public IP if it matches the caller's
			ip, err := strconv.ParseInt(publicip, 10, 32)
			if err != nil {
				logging.Error(moduleName, "Server has invalid public IP value:", aurora.Cyan(publicip))
			}

			fb = binary.BigEndian.AppendUint32(fb, uint32(ip))

			var port string
			port, exists = server["publicport"]
			if !exists {
				// Fall back to local port if public port doesn't exist
				if port, exists = server["localport"]; !exists {
					logging.Error(moduleName, "Server exists without port (publicip =", aurora.Cyan(publicip).String()+")")
					return
				}
			}

			portValue, err := strconv.ParseUint(port, 10, 16)
			if err != nil {
				logging.Error(moduleName, "Server has invalid port value:", aurora.Cyan(port))
				return
			}

			if portValue < 1024 {
				logging.Error(moduleName, "Server uses reserved port:", aurora.Cyan(portValue))
				return
			}

			flags |= NonstandardPortFlag
			fb = binary.BigEndian.AppendUint16(fb, uint16(portValue))

			// Use the first local IP if it exists
			if localip0, exists := server["localip0"]; exists {
				flags |= PrivateIPFlag
				if lip, _, ok := common.ParseIPv4(localip0); ok {
					fb = append(fb, lip[0], lip[1], lip[2], lip[3])
				} else {
					logging.Error(moduleName, "Server has invalid local IP:", aurora.Cyan(localip0))
					return
				}
			}

			if localport, exists := server["localport"]; exists {
				portValue, err = strconv.ParseUint(localport, 10, 16)
				if err != nil {
					logging.Error(moduleName, "Server has invalid local port value:", aurora.Cyan(localport))
					return
				}

				flags |= NonstandardPrivatePortFlag
				fb = binary.BigEndian.AppendUint16(fb, uint16(portValue))
			}

			flags |= ICMPIPFlag
			fb = append(fb, 0, 0, 0, 0)
		} else {
			// Regular server, hide the public IP until match reservation is made
			var searchIDStr string
			if searchIDStr, exists = server["+searchid"]; !exists {
				logging.Error(moduleName, "Server exists without search ID")
				return
			}

			searchID, err := strconv.ParseInt(searchIDStr, 10, 64)
			if err != nil {
				logging.Error(moduleName, "Server has invalid search ID value:", aurora.Cyan(searchIDStr))
			}

			// Append low value as public IP
			fb = binary.BigEndian.AppendUint32(fb, uint32(searchID&0xffffffff))
			// Append high value as public port
			flags |= NonstandardPortFlag
			fb = binary.BigEndian.AppendUint16(fb, uint16((searchID>>32)&0xffff))

			flags |= PrivateIPFlag | NonstandardPrivatePortFlag
			fb = append(fb, 0, 0, 0, 0, 0, 0)

			flags |= ICMPIPFlag
			fb = append(fb, 0, 0, 0, 0)
		}

		// Append the server buffer to the output
		output = append(output, flags)
		output = append(output, fb...)

		if (flags & HasKeysFlag) == 0 {
			// Server does not have keys, so skip them
			return
		}

		// Add the requested fields
		for _, field := range fieldList {
			output = append(output, 0xff)

			if str, exists := server[field]; exists {
				output = append(output, str...)
			}

			// Add null terminator
			output = append(output, 0x00)
		}
	}

	if options&NoServerListOption == 0 && filter != "" && filter != " " && filter != "0" {
		if match := regexSelfLookup.FindStringSubmatch(filter); match != nil {
			// Self lookup is handled differently
			for _, server := range filterSelfLookup(moduleName, queryGame, match[1], callerPublicIP) {
				appendServer(server)
			}
		} else {
			// Stream directly into output buffer with zero map clones!
			visitFilteredServers(moduleName, queryGame, filter, appendServer)
		}
	}

	if options&NoServerListOption == 0 {
		// Server with 0 flags and IP of 0xffffffff terminates the list
		output = append(output, []byte{0x00, 0xff, 0xff, 0xff, 0xff}...)
	}

	// Write the encrypted reply using a pooled buffer (zero alloc on steady state).
	encPtr := encBufPool.Get().(*[]byte)
	encrypted := common.EncryptTypeXTo((*encPtr)[:0], []byte(gameInfo.SecretKey), challenge, output)
	if err := common.SendPacket(ServerName, connIndex, encrypted); err != nil {
		logging.Error(moduleName, "Failed to send packet:", err)
	}
	if cap(encrypted) <= 64*1024 {
		*encPtr = encrypted[:0]
		encBufPool.Put(encPtr)
	}
}

func handleSendMessageRequest(moduleName string, connIndex uint64, address string, buffer []byte) {
	common.MaybeUnused(connIndex)

	if len(buffer) < 9 {
		return
	}

	// Read search ID from buffer
	searchID := uint64(binary.BigEndian.Uint32(buffer[3:7]))
	searchID |= uint64(binary.BigEndian.Uint16(buffer[7:9])) << 32

	if logging.IsLevelEnabled(1) {
		logging.Notice(moduleName, "Send message from to", aurora.Cyan(fmt.Sprintf("%012x", searchID)))
	}

	go qr2.SendClientMessage(address, searchID, buffer[9:])
}
