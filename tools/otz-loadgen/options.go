// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"time"
)

type options struct {
	realisticOptions
	login, accounts, data, target, spell string
	bots, ramp                           int
	duration, timeout                    time.Duration
	seed                                 int64
	skipItemsVersion                     bool
}

func parseOptions(args []string, stderr io.Writer) (options, error) {
	f := flag.NewFlagSet("otz-loadgen", flag.ContinueOnError)
	f.SetOutput(stderr)
	var o options
	f.StringVar(&o.login, "login", "127.0.0.1:7171", "login address (loopback, or private IPv4 with --realistic)")
	f.IntVar(&o.bots, "bots", 1, "simultaneous sessions (1–1000)")
	f.StringVar(&o.accounts, "accounts", "", "CSV with account,password,character")
	f.StringVar(&o.data, "data", "", "test datapack directory")
	f.IntVar(&o.ramp, "ramp", 4, "combined TCP opens per second (1–8)")
	f.DurationVar(&o.duration, "duration", 60*time.Second, "time at the requested load")
	f.DurationVar(&o.timeout, "timeout", 5*time.Second, "operation timeout")
	f.Int64Var(&o.seed, "seed", 1, "action sequence seed")
	f.StringVar(&o.target, "target", "Training Monk", "visible training monster name")
	f.StringVar(&o.spell, "spell", "utevo lux", "spoken words of a training spell that spends mana or sets light")
	f.BoolVar(&o.skipItemsVersion, "skip-items-version", true, "load items.otb when its client version is not 8.60 (same default as skipItemsVersionCheck)")
	o.realisticOptions.flags(f)
	if err := f.Parse(args); err != nil {
		return options{}, err
	}
	if err := o.validate(f.NArg()); err != nil {
		fmt.Fprintln(stderr, err)
		return options{}, err
	}
	return o, nil
}

func (o *options) validate(positional int) error {
	o.spell = strings.TrimSpace(o.spell)
	if o.returnRoutesPath != "" && !o.realistic {
		return errors.New("--return-routes requires --realistic")
	}
	if err := sourceRangeOK(o.ipFirst, o.ipCount); err != nil {
		return err
	}
	if !o.realistic && (o.ipFirst != 0 || o.ipCount != 0) {
		return errors.New("source range requires --realistic")
	}
	if positional != 0 || o.bots < 1 || o.bots > 1000 || o.ramp < 1 || o.ramp > 8 || o.duration <= 0 ||
		o.timeout <= 0 || o.accounts == "" || o.data == "" || o.target == "" || o.spell == "" {
		return errors.New("invalid flags: see --help")
	}
	address := loopbackAddress
	if o.realistic {
		if err := o.realisticOptions.validate(); err != nil {
			return err
		}
		address = realisticAddress
	}
	addr, err := address(o.login)
	if err != nil {
		return fmt.Errorf("--login: %w", err)
	}
	o.login = addr
	return nil
}

func loopbackAddress(raw string) (string, error) {
	host, port, err := net.SplitHostPort(raw)
	if err == nil {
		if strings.EqualFold(host, "localhost") {
			host = "127.0.0.1"
		}
		ip, ipErr := netip.ParseAddr(host)
		p, portErr := strconv.ParseUint(port, 10, 16)
		if ipErr == nil && ip.Zone() == "" && ip.Unmap().IsLoopback() && portErr == nil && p != 0 {
			return netip.AddrPortFrom(ip.Unmap(), uint16(p)).String(), nil
		}
	}
	return "", errors.New("expected a loopback IP or localhost and a valid TCP port")
}

type realisticOptions struct {
	realistic, diurnal                                               bool
	sessionMin, sessionMax, thinkMin, thinkMax, burstEvery, opsEvery time.Duration
	burstSize                                                        int
	opsFile, raid, bankNPC, shopNPC, returnRoutesPath                string
	ipFirst, ipCount                                                 int
	returnRoutes                                                     *routeBook
}

func (o *realisticOptions) flags(f *flag.FlagSet) {
	f.BoolVar(&o.realistic, "realistic", false, "run mixed 8.60 player profiles")
	f.BoolVar(&o.diurnal, "diurnal", false, "fit a 24-hour population cycle into the run duration")
	f.DurationVar(&o.sessionMin, "session-min", 10*time.Minute, "shortest realistic session")
	f.DurationVar(&o.sessionMax, "session-max", 90*time.Minute, "longest realistic session")
	f.DurationVar(&o.thinkMin, "think-min", 400*time.Millisecond, "shortest player think time")
	f.DurationVar(&o.thinkMax, "think-max", 2200*time.Millisecond, "longest player think time")
	f.IntVar(&o.burstSize, "burst-size", 0, "extra login slots per burst, within --bots and --ramp")
	f.DurationVar(&o.burstEvery, "burst-every", 0, "time between login bursts")
	f.StringVar(&o.opsFile, "ops-account", "", "CSV with a separate GM account as its first record")
	f.DurationVar(&o.opsEvery, "ops-every", 20*time.Minute, "time between successive GM commands")
	f.StringVar(&o.raid, "raid", "", "name of a raid configured on the test server")
	f.StringVar(&o.bankNPC, "bank-npc", "", "bank NPC near the merchant characters")
	f.StringVar(&o.shopNPC, "shop-npc", "", "shop NPC near the merchant characters")
	f.IntVar(&o.ipFirst, "ip-first", 0, "first loopback source octet for realistic bots")
	f.IntVar(&o.ipCount, "ip-count", 0, "source addresses from 127.0.0.ip-first; both 0 leave the source unbound")
	f.StringVar(&o.returnRoutesPath, "return-routes", "", "offline temple-to-stand routes for a churn on another floor")
}

func (o realisticOptions) validate() error {
	if o.sessionMin <= 0 || o.sessionMax < o.sessionMin || o.thinkMin <= 0 || o.thinkMax < o.thinkMin ||
		o.burstSize < 0 || o.burstSize > 1000 || o.burstEvery < 0 || (o.burstSize > 0) != (o.burstEvery > 0) ||
		o.opsEvery <= 0 || (o.raid != "" && o.opsFile == "") || strings.ContainsAny(o.raid+o.bankNPC+o.shopNPC, "\r\n\x00") {
		return errors.New("invalid realistic flags: see --help")
	}
	return nil
}

func realisticAddress(raw string) (string, error) {
	if addr, err := loopbackAddress(raw); err == nil {
		return addr, nil
	}
	if addr, err := netip.ParseAddrPort(raw); err == nil && addr.Port() != 0 &&
		addr.Addr().Is4() && addr.Addr().IsPrivate() {
		return addr.String(), nil
	}
	return "", errors.New("expected loopback or a literal private IPv4 address with a valid TCP port")
}

func opsAccount(o options, accounts []account) (*account, error) {
	if o.opsFile == "" {
		return nil, nil
	}
	ops, err := readAccounts(o.opsFile, 1)
	if err != nil {
		return nil, fmt.Errorf("--ops-account: %w", err)
	}
	for _, a := range accounts {
		if strings.EqualFold(a.name, ops[0].name) || strings.EqualFold(a.character, ops[0].character) {
			return nil, errors.New("--ops-account must be separate from the player accounts")
		}
	}
	return &ops[0], nil
}
