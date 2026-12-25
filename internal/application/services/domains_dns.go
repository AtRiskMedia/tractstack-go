package services

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

// dnsResolvers returns the resolvers to ask, as host:port. They are the nameservers of
// /etc/resolv.conf, which a site's box can read. Tests replace it.
var dnsResolvers = func() []string {
	f, err := os.Open("/etc/resolv.conf")
	if err != nil {
		return nil
	}
	defer f.Close()
	var servers []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) >= 2 && fields[0] == "nameserver" {
			servers = append(servers, net.JoinHostPort(fields[1], "53"))
		}
	}
	return servers
}

// errNoResolver says that no resolver answered: not the same as "no record".
var errNoResolver = errors.New("no DNS resolver could be reached")

// lookupCNAMERecord returns what name is a CNAME to, lower-case and without its final
// dot, or "" when it has no CNAME record.
//
// net.LookupCNAME is not used: it is only promised to work when the name ends in address
// records, and the record asked for here (_acme-challenge.<name>) points at a name that
// has none. So the one question is asked directly.
func lookupCNAMERecord(ctx context.Context, name string) (string, error) {
	fqdn := strings.TrimSuffix(name, ".") + "."
	question, err := dnsmessage.NewName(fqdn)
	if err != nil {
		return "", fmt.Errorf("not a DNS name: %s", name)
	}
	query := dnsmessage.Message{
		Header: dnsmessage.Header{ID: uint16(time.Now().UnixNano()), RecursionDesired: true},
		Questions: []dnsmessage.Question{{
			Name:  question,
			Type:  dnsmessage.TypeCNAME,
			Class: dnsmessage.ClassINET,
		}},
	}
	packed, err := query.Pack()
	if err != nil {
		return "", err
	}
	for _, server := range dnsResolvers() {
		answer, err := exchangeDNS(ctx, "udp", server, packed)
		if err == nil && answer.Header.Truncated {
			answer, err = exchangeDNS(ctx, "tcp", server, packed)
		}
		if err != nil || answer.Header.ID != query.Header.ID {
			continue
		}
		for _, resource := range answer.Answers {
			if cname, ok := resource.Body.(*dnsmessage.CNAMEResource); ok &&
				strings.EqualFold(resource.Header.Name.String(), fqdn) {
				return strings.ToLower(strings.TrimSuffix(cname.CNAME.String(), ".")), nil
			}
		}
		// The resolver answered and named no CNAME: the name has none (or does not exist).
		return "", nil
	}
	return "", errNoResolver
}

// exchangeDNS sends one packed query and returns the parsed answer.
func exchangeDNS(ctx context.Context, network, server string, packed []byte) (*dnsmessage.Message, error) {
	dialer := net.Dialer{Timeout: 3 * time.Second}
	conn, err := dialer.DialContext(ctx, network, server)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	deadline := time.Now().Add(3 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = conn.SetDeadline(deadline)

	out := packed
	if network == "tcp" {
		out = append([]byte{byte(len(packed) >> 8), byte(len(packed))}, packed...)
	}
	if _, err := conn.Write(out); err != nil {
		return nil, err
	}
	buf := make([]byte, 65535)
	var n int
	if network == "tcp" {
		var size [2]byte
		if _, err := readFull(conn, size[:]); err != nil {
			return nil, err
		}
		n = int(size[0])<<8 | int(size[1])
		if _, err := readFull(conn, buf[:n]); err != nil {
			return nil, err
		}
	} else {
		if n, err = conn.Read(buf); err != nil {
			return nil, err
		}
	}
	var answer dnsmessage.Message
	if err := answer.Unpack(buf[:n]); err != nil {
		return nil, err
	}
	return &answer, nil
}

func readFull(conn net.Conn, buf []byte) (int, error) {
	read := 0
	for read < len(buf) {
		n, err := conn.Read(buf[read:])
		if err != nil {
			return read, err
		}
		read += n
	}
	return read, nil
}

// lookupAddresses returns the addresses a name resolves to, sorted, or none. Tests
// replace it.
var lookupAddresses = func(ctx context.Context, name string) []string {
	var resolver net.Resolver
	addrs, err := resolver.LookupHost(ctx, name)
	if err != nil {
		return nil
	}
	return sortedUnique(addrs)
}
