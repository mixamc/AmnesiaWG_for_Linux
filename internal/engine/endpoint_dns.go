// SPDX-License-Identifier: MIT
package engine

import (
	"context"
	"errors"
	"net"
	"strconv"
	"syscall"
)

// EndpointResolver resolves the server before its tunnel exists. Its socket
// mark bypasses our policy/DNS-capture chains just like the tunnel's outer UDP.
// Connect holds the service mutex: re-entering the routing DNS proxy here would
// wait for that same mutex until the connection attempt timed out.
// Resolve never calls this resolver while the kill switch is armed.
func EndpointResolver() *net.Resolver {
	mark, _ := strconv.Atoi(Table)
	return &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
		dialer := net.Dialer{Control: func(_, _ string, raw syscall.RawConn) error {
			var socketErr error
			err := raw.Control(func(fd uintptr) {
				socketErr = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_MARK, mark)
			})
			return errors.Join(err, socketErr)
		}}
		return dialer.DialContext(ctx, network, address)
	}}
}
