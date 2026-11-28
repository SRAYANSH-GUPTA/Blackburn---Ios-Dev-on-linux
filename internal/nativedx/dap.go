package nativedx

import (
	"context"
	"fmt"
	"io"
	"regexp"
	"strconv"

	"blackburn/internal/config"
)

func RewriteDAPPaths(payload []byte, localRoot, remoteRoot string, toRemote bool) ([]byte, error) {
	src, dst := localRoot, remoteRoot
	if !toRemote {
		src, dst = dst, src
	}
	return rewriteJSON(payload, func(s string) string { return replaceRoot(s, src, dst) })
}

func ProxyDAP(ctx context.Context, localIn io.Reader, localOut io.Writer, remoteIn io.Reader, remoteOut io.Writer, localRoot, remoteRoot string) error {
	return proxy(ctx, localIn, localOut, remoteIn, remoteOut, func(b []byte, remote bool) ([]byte, error) {
		return RewriteDAPPaths(b, localRoot, remoteRoot, remote)
	})
}

type Runner func(ctx context.Context, args, env []string) (string, error)

func LaunchWaitForDebugger(ctx context.Context, run Runner, env []string, ep config.Endpoint, udid, bundleID string) (int, error) {
	if run == nil || udid == "" || bundleID == "" || !sshEndpoint.MatchString(ep.SSH) {
		return 0, fmt.Errorf("runner, SSH endpoint, simulator UDID and bundle ID are required")
	}
	out, err := run(ctx, []string{"ssh", "-T", "-o", "BatchMode=yes", ep.SSH,
		"xcrun simctl launch --wait-for-debugger " + quote(udid) + " " + quote(bundleID)}, env)
	if err != nil {
		return 0, err
	}
	match := regexp.MustCompile("(?m)^" + regexp.QuoteMeta(bundleID) + `:[ \t]*([0-9]+)[ \t]*\r?$`).FindStringSubmatch(out)
	if match == nil {
		return 0, fmt.Errorf("simctl returned no PID for %s", bundleID)
	}
	pid, err := strconv.Atoi(match[1])
	if err != nil || pid <= 0 {
		return 0, fmt.Errorf("invalid simctl PID %q", match[1])
	}
	return pid, nil
}

func GuestDAPCommand(ep config.Endpoint) []string {
	if !sshEndpoint.MatchString(ep.SSH) {
		return nil
	}
	return []string{"ssh", "-T", "-o", "BatchMode=yes", ep.SSH, "xcrun", "lldb-dap"}
}
