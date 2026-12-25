#!/usr/bin/env bash
# fh-firewall: the family hub's firewall for module and build traffic.
#
#   fh-firewall apply --source CIDR [--source CIDR ...] [--iface NAME=CIDR ...] [--dns IP ...] [--dns-from CIDR=IP ...]
#                     [--worker IP=CIDR[,IP:PORT] ...] [--tun]
#   fh-firewall remove
#   fh-firewall show
#
# The deployer runs it in a one-shot helper container (network_mode: host, NET_ADMIN) when it starts and then every
# minute. The sources are the module pool (10.231.0.0/16), the subnets of the stack's networks outside it, and
# Docker's default bridge, IPv4 and IPv6; the interfaces are the bridges of those networks with their subnets.
#
# For every source, new connections are dropped when they go to the host itself (INPUT) or, routed (FORWARD, through
# DOCKER-USER), to 10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16, 169.254.0.0/16 (the metadata service of most clouds),
# 168.63.129.16 (Azure's host agent endpoint, a public address) and 100.64.0.0/10, or for IPv6 to fc00::/7,
# fe80::/10, fec0::/10, ::ffff:0:0/96, 64:ff9b::/96 and 64:ff9b:1::/48. A packet that comes in on one of
# the interfaces with a source outside its subnet is dropped (a build step has NET_RAW and may forge one), and
# nothing that comes in on them reaches the host but DNS and, for IPv6, neighbour discovery. Open stay: replies to
# connections others opened, traffic inside one bridge network (one module's /24), DNS (udp and tcp 53) to the
# resolvers named with --dns and to 168.63.129.16, which is also an Azure VM's resolver, DNS from one source to a
# resolver named for it with --dns-from (the deployer names the ones Docker's default bridge gets, for the build steps
# that run there, where the host's resolver is systemd-resolved's stub with private upstreams), and the public
# internet. A connection a source opened is checked packet by packet, so one made while the firewall was gone ends
# when it is applied again.
#
# A worker (--worker IP=CIDR,MAIN:PORT: the worker's address, its module's /24 and the module's main process) is one
# person's throw-away container on its module's bridge. Inside that /24 it reaches the main process on its port and
# nothing else: not the hub's address there, the module's processes or the other workers. Outside the /24 the rules
# above hold for it as for its module. Traffic inside one bridge reaches these rules only through the kernel's bridge
# netfilter (br_netfilter with net.bridge.bridge-nf-call-iptables=1); apply reports whether it is on
# ("fh-firewall: bridged: on" or "off"), and the deployer starts no worker while it is off.
#
# With --tun (the hub has WireGuard tunnels, docs/SECURITY.md §5, "Tunnels") the IPv4 FAMILY-HUB jumps, right after
# its jump to FAMILY-HUB-WRK, to FAMILY-HUB-TUN, whose rules belong to the deployer's tunnel daemon: it accepts
# private destinations only out of a tunnel's own interface for the routes with lan: true, and drops what a
# kill-switch route would send another way. apply makes that chain when it is missing (never emptying it); without
# --tun FAMILY-HUB has no jump and apply deletes the chain, so without tunnels the rules are exactly what they are
# without this option.
#
# The rules live in chains of their own per address family: FAMILY-HUB, the first rule of DOCKER-USER, and
# FAMILY-HUB-INPUT, the first rule of INPUT; for IPv4 also FAMILY-HUB-WRK, the workers' chain, which FAMILY-HUB jumps
# to once, after the replies and before the rules of the sources (and before FAMILY-HUB-TUN: no accept of the
# tunnels' passes over a worker's limits inside its /24). When FORWARD has lost Docker's jump to DOCKER-USER (after
# iptables -F),
# FAMILY-HUB is hooked into FORWARD itself until the jump is back. Each chain starts with a comment that holds a
# fingerprint of its rules, so apply writes only what is not in place: running it again changes nothing and writes
# nothing. It prints a line for everything it did not find as it should be,
#   fh-firewall: missing: …   a chain, its rules or a jump was gone (a flush, a firewall reload, a reboot)
#   fh-firewall: changed: …   it was there, but not as applied
#   fh-firewall: note: …      for the record
# and then "fh-firewall: in place …" or "fh-firewall: applied …". remove deletes the jumps and the chains.
#
# The backend (nf_tables or legacy) of each family is the one whose filter table holds Docker's DOCKER-USER chain;
# the legacy tables are only read when the kernel already has them, so a probe never creates them. IPv6 sources need
# Docker's IPv6 DOCKER-USER: without it apply fails, and nothing starts (fail closed).
set -euo pipefail

readonly FWD=FAMILY-HUB
readonly IN=FAMILY-HUB-INPUT
readonly WRK=FAMILY-HUB-WRK
readonly TUN=FAMILY-HUB-TUN # the tunnel daemon's rules (--tun), IPv4 only
# Where the kernel says whether bridged IPv4 traffic passes iptables; missing without br_netfilter.
BRIDGE_NF=/proc/sys/net/bridge/bridge-nf-call-iptables
readonly PRIVATE4=(10.0.0.0/8 172.16.0.0/12 192.168.0.0/16 169.254.0.0/16 168.63.129.16/32 100.64.0.0/10)
readonly PRIVATE6=(fc00::/7 fe80::/10 fec0::/10 ::ffff:0:0/96 64:ff9b::/96 64:ff9b:1::/48)
# Azure's host agent endpoint is also the resolver of an Azure VM. Build steps on Docker's default bridge ask it
# directly even when the deployer's own DNS goes elsewhere (systemd-resolved), so DNS to it stays open whatever
# --dns names; everything else to it is dropped with PRIVATE4.
readonly AZURE_DNS=168.63.129.16
# Router and neighbour solicitations and neighbour advertisements: without them nothing on an IPv6 bridge finds its
# gateway.
readonly NDP=(133 135 136)

SOURCES4=()
SOURCES6=()
IFACES4=()
IFACES6=()
DNS=()
DNSFROM=() # CIDR=IP: DNS from that source to that resolver only
WORKERS=() # IP=CIDR[,IP:PORT]: a worker, its module's /24 and, while it runs, the module's main process
TUNNELS=0  # --tun: FAMILY-HUB jumps to FAMILY-HUB-TUN
WROTE=0

die() {
  printf 'fh-firewall: %s\n' "$*" >&2
  exit 1
}

usage() {
  printf 'usage:\n  fh-firewall apply --source CIDR [--source CIDR ...] [--iface NAME=CIDR ...] [--dns IP ...]' >&2
  printf ' [--dns-from CIDR=IP ...] [--worker IP=CIDR[,IP:PORT] ...] [--tun]\n  fh-firewall remove\n' >&2
  printf '  fh-firewall show\n' >&2
  exit 2
}

# dns_from SOURCE OPEN... prints the resolvers --dns-from names for SOURCE, one a line, but those in OPEN: the
# resolvers every source may ask already.
dns_from() {
  local s=$1 entry d
  shift
  for entry in "${DNSFROM[@]}"; do
    d=${entry#*=}
    if [[ ${entry%%=*} == "$s" && " $* " != *" $d "* ]]; then
      printf '%s\n' "$d"
    fi
  done
}

# fact KIND TEXT reports what apply found: KIND is missing, changed or note.
fact() {
  printf 'fh-firewall: %s: %s\n' "$1" "$2"
}

is_ipv4() {
  local ip=$1 octet octets
  [[ $ip =~ ^[0-9]{1,3}\.[0-9]{1,3}\.[0-9]{1,3}\.[0-9]{1,3}$ ]] || return 1
  IFS=. read -r -a octets <<<"$ip"
  for octet in "${octets[@]}"; do
    ((10#$octet <= 255)) || return 1
  done
}

is_cidr4() {
  local cidr=$1
  [[ $cidr == */* ]] || return 1
  is_ipv4 "${cidr%/*}" || return 1
  [[ ${cidr#*/} =~ ^([0-9]|[12][0-9]|3[0-2])$ ]]
}

# is_cidr6 checks the form only; ip6tables refuses a malformed address, and then apply fails.
is_cidr6() {
  local cidr=$1
  [[ $cidr =~ ^[0-9a-fA-F:.]+/([0-9]|[1-9][0-9]|1[01][0-9]|12[0-8])$ && ${cidr%/*} == *:* ]]
}

is_iface() {
  [[ $1 =~ ^[A-Za-z0-9][A-Za-z0-9_.-]{0,14}$ ]]
}

# is_worker checks a --worker entry: IP=CIDR or IP=CIDR,IP:PORT, all IPv4, the port 1 to 65535.
is_worker() {
  local entry=$1 rest dst port
  [[ $entry == *=* ]] || return 1
  rest=${entry#*=}
  is_ipv4 "${entry%%=*}" || return 1
  is_cidr4 "${rest%%,*}" || return 1
  [[ $rest == *,* ]] || return 0
  dst=${rest#*,}
  [[ $dst == *:* ]] || return 1
  port=${dst##*:}
  is_ipv4 "${dst%:*}" || return 1
  [[ $port =~ ^[0-9]{1,5}$ ]] && ((10#$port >= 1 && 10#$port <= 65535))
}

# bridged prints on when the kernel passes bridged IPv4 traffic through iptables, else off.
bridged() {
  local v=""
  v=$(cat "$BRIDGE_NF" 2>/dev/null) || v=""
  if [[ $v == 1 ]]; then
    printf 'on\n'
  else
    printf 'off\n'
  fi
}

# has_docker_user tells whether the filter table of a backend holds DOCKER-USER. The dump is read whole: with
# pipefail, grep -q would end the pipe early and make the save command fail.
has_docker_user() {
  local dump
  dump=$("$1" -t filter 2>/dev/null) || return 1
  [[ $'\n'$dump == *$'\n:DOCKER-USER '* ]]
}

# backend V prints the backend of address family V (4 or 6) whose filter table holds DOCKER-USER, or nothing.
backend() {
  local cmd=iptables names=/proc/net/ip_tables_names
  if [[ $1 == 6 ]]; then
    cmd=ip6tables
    names=/proc/net/ip6_tables_names
  fi
  if command -v "$cmd-nft-save" >/dev/null && has_docker_user "$cmd-nft-save"; then
    printf '%s-nft\n' "$cmd"
  elif grep -qx filter "$names" 2>/dev/null && command -v "$cmd-legacy-save" >/dev/null &&
    has_docker_user "$cmd-legacy-save"; then
    printf '%s-legacy\n' "$cmd"
  fi
}

# rules IPT CHAIN prints the rules of a chain, without the comments some iptables versions add; nothing when the
# chain does not exist.
rules() {
  "$1" -S "$2" 2>/dev/null | grep -- '^-A ' || true
}

# fwd_rules V prints the rules of FAMILY-HUB for address family V, its fingerprint aside.
fwd_rules() {
  local v=$1 s d p entry
  local -n srcs=SOURCES$v ifaces=IFACES$v
  local -a private=("${PRIVATE4[@]}") dns=("${DNS[@]}") own=()
  if [[ " ${DNS[*]} " != *" $AZURE_DNS "* ]]; then
    dns+=("$AZURE_DNS")
  fi
  if [[ $v == 6 ]]; then
    private=("${PRIVATE6[@]}")
  fi
  for entry in "${ifaces[@]}"; do
    if [[ $v == 6 ]]; then
      # Link-local and unspecified sources are never routed (the kernel drops them); on a bridge they carry
      # neighbour discovery.
      printf -- '-A %s -s fe80::/10 -i %s -j RETURN\n' "$FWD" "${entry%%=*}"
      printf -- '-A %s -s ::/128 -i %s -j RETURN\n' "$FWD" "${entry%%=*}"
    fi
    printf -- '-A %s ! -s %s -i %s -j DROP\n' "$FWD" "${entry#*=}" "${entry%%=*}"
  done
  # Replies to what others opened pass at once. What a source opened itself is checked packet by packet, so a
  # connection made while the firewall was gone (a flush, a reload) ends as soon as it is applied again.
  printf -- '-A %s -m conntrack --ctstate RELATED,ESTABLISHED --ctdir REPLY -j RETURN\n' "$FWD"
  if [[ $v == 4 ]]; then
    # A worker's traffic inside its module's /24 is the workers' chain's to decide; the rest comes back here.
    printf -- '-A %s -j %s\n' "$FWD" "$WRK"
    if ((TUNNELS)); then
      # The tunnels' rules (the deployer's tunnel daemon) come before every source's drops of the private ranges,
      # and after the workers' chain, so that none of their accepts passes over a worker's limits.
      printf -- '-A %s -j %s\n' "$FWD" "$TUN"
    fi
  fi
  for s in "${srcs[@]}"; do
    # Bridged, not routed: both ends sit on the same bridge network, which is one module's /24.
    printf -- '-A %s -s %s -m physdev --physdev-is-bridged -j RETURN\n' "$FWD" "$s"
    if [[ $v == 4 ]]; then
      mapfile -t own < <(dns_from "$s" "${dns[@]}")
      for d in "${dns[@]}" "${own[@]}"; do
        for p in udp tcp; do
          printf -- '-A %s -s %s -d %s/32 -p %s -m %s --dport 53 -j RETURN\n' "$FWD" "$s" "$d" "$p" "$p"
        done
      done
    fi
    for d in "${private[@]}"; do
      printf -- '-A %s -s %s -d %s -j DROP\n' "$FWD" "$s" "$d"
    done
  done
}

# wrk_rules prints the rules of FAMILY-HUB-WRK (IPv4), its fingerprint aside: each worker reaches its module's main
# process on its port, when given, and nothing else of its module's /24. Its traffic out of the /24 returns to
# FAMILY-HUB, whose rules for the module pool decide it (DNS, the private ranges, the internet), and the host stays
# FAMILY-HUB-INPUT's.
wrk_rules() {
  local entry rest dst
  for entry in "${WORKERS[@]}"; do
    rest=${entry#*=}
    if [[ $rest == *,* ]]; then
      dst=${rest#*,}
      printf -- '-A %s -s %s/32 -d %s/32 -p tcp -m tcp --dport %s -j RETURN\n' "$WRK" "${entry%%=*}" "${dst%:*}" \
        "${dst##*:}"
    fi
    printf -- '-A %s -s %s/32 -d %s -j DROP\n' "$WRK" "${entry%%=*}" "${rest%%,*}"
  done
}

# in_rules V prints the rules of FAMILY-HUB-INPUT for address family V, its fingerprint aside.
in_rules() {
  local v=$1 s d p t entry
  local -n srcs=SOURCES$v ifaces=IFACES$v
  local -a own=()
  printf -- '-A %s -m conntrack --ctstate RELATED,ESTABLISHED --ctdir REPLY -j RETURN\n' "$IN"
  if [[ $v == 6 ]]; then
    for t in "${NDP[@]}"; do
      printf -- '-A %s -p ipv6-icmp -m icmp6 --icmpv6-type %s -j RETURN\n' "$IN" "$t"
    done
  fi
  for s in "${srcs[@]}"; do
    if [[ $v == 4 ]]; then
      mapfile -t own < <(dns_from "$s" "${DNS[@]}")
      for d in "${DNS[@]}" "${own[@]}"; do
        for p in udp tcp; do
          printf -- '-A %s -s %s -d %s/32 -p %s -m %s --dport 53 -j RETURN\n' "$IN" "$s" "$d" "$p" "$p"
        done
      done
    fi
    printf -- '-A %s -s %s -j DROP\n' "$IN" "$s"
  done
  for entry in "${ifaces[@]}"; do
    printf -- '-A %s -i %s -j DROP\n' "$IN" "${entry%%=*}"
  done
}

fingerprint() {
  printf '%s\n' "$@" | sha256sum | cut -c1-16
}

# chain_state IPT CHAIN FINGERPRINT COUNT prints ok, missing, empty or differs.
chain_state() {
  local ipt=$1 chain=$2 fp=$3 count=$4
  local -a lines=()
  if ! "$ipt" -S "$chain" >/dev/null 2>&1; then
    printf 'missing\n'
    return 0
  fi
  mapfile -t lines < <(rules "$ipt" "$chain")
  if ((${#lines[@]} == 0)); then
    printf 'empty\n'
  elif ((${#lines[@]} == count)) && [[ ${lines[0]} == "-A $chain -m comment --comment \"fh-firewall:$fp\"" ||
    ${lines[0]} == "-A $chain -m comment --comment fh-firewall:$fp" ]]; then
    printf 'ok\n'
  else
    printf 'differs\n'
  fi
}

# report NAME CHAIN STATE says what was wrong with a chain.
report() {
  case $3 in
    missing) fact missing "the $1 chain $2" ;;
    empty) fact missing "the rules of the $1 chain $2" ;;
    differs) fact changed "the rules of the $1 chain $2" ;;
  esac
}

# hook IPT NAME CHAIN TARGET [WHAT] makes "-j TARGET" the first rule of CHAIN, exactly once. WHAT is how a missing
# jump is reported.
hook() {
  local ipt=$1 name=$2 chain=$3 target=$4 jump="-A $3 -j $4" line i=0 k found=0
  local what=${5:-"the $2 jump from $3 to $4"}
  local -a lines=() extra=()
  mapfile -t lines < <(rules "$ipt" "$chain")
  for line in "${lines[@]}"; do
    if [[ $line == "$jump" ]]; then
      found=1
    fi
  done
  if ((${#lines[@]} == 0)) || [[ ${lines[0]} != "$jump" ]]; then
    if ((found)); then
      fact changed "the $name jump from $chain to $target was not its first rule"
    else
      fact missing "$what"
    fi
    "$ipt" -I "$chain" 1 -j "$target"
    WROTE=1
    mapfile -t lines < <(rules "$ipt" "$chain")
  fi
  for line in "${lines[@]}"; do
    i=$((i + 1))
    if [[ $line == "$jump" ]] && ((i > 1)); then
      extra+=("$i")
    fi
  done
  for ((k = ${#extra[@]} - 1; k >= 0; k--)); do
    "$ipt" -D "$chain" "${extra[k]}"
    WROTE=1
  done
}

# hook_forward IPT NAME: FORWARD reaches FAMILY-HUB through Docker's jump to DOCKER-USER. When that jump is gone, as
# after iptables -F, FAMILY-HUB is hooked into FORWARD itself, and unhooked again once Docker has put its jump back.
hook_forward() {
  local ipt=$1 name=$2 line docker=0 ours=0
  local -a lines=()
  mapfile -t lines < <(rules "$ipt" FORWARD)
  for line in "${lines[@]}"; do
    if [[ $line == "-A FORWARD -j DOCKER-USER" ]]; then
      docker=1
    elif [[ $line == "-A FORWARD -j $FWD" ]]; then
      ours=1
    fi
  done
  if ((docker)); then
    if ((ours)); then
      while "$ipt" -C FORWARD -j "$FWD" 2>/dev/null; do
        "$ipt" -D FORWARD -j "$FWD"
      done
      WROTE=1
      fact note "Docker's $name jump from FORWARD to DOCKER-USER is back: $FWD is no longer hooked into FORWARD itself"
    fi
    return 0
  fi
  hook "$ipt" "$name" FORWARD "$FWD" "Docker's $name jump from FORWARD to DOCKER-USER: $FWD is hooked into FORWARD itself"
}

# unhook IPT deletes the jumps and the chains of the firewall.
unhook() {
  local ipt=$1 pair chain target
  for pair in "DOCKER-USER:$FWD" "INPUT:$IN" "FORWARD:$FWD"; do
    chain=${pair%%:*}
    target=${pair#*:}
    while "$ipt" -C "$chain" -j "$target" 2>/dev/null; do
      "$ipt" -D "$chain" -j "$target"
    done
  done
  # FAMILY-HUB goes first: flushing it drops its jumps to FAMILY-HUB-WRK and FAMILY-HUB-TUN, which can then be
  # deleted.
  for chain in "$FWD" "$IN" "$WRK" "$TUN"; do
    "$ipt" -F "$chain" 2>/dev/null || true
    "$ipt" -X "$chain" 2>/dev/null || true
  done
}

# tun_chain IPT, for IPv4: with --tun FAMILY-HUB-TUN exists before FAMILY-HUB jumps to it (made empty when missing,
# never emptied: its rules are the tunnel daemon's); without, it goes once FAMILY-HUB no longer jumps to it.
tun_chain() {
  local ipt=$1
  if ((TUNNELS)); then
    if ! "$ipt" -S "$TUN" >/dev/null 2>&1; then
      "$ipt" -N "$TUN"
      WROTE=1
      fact note "made the empty chain $TUN; the tunnel daemon fills it"
    fi
  elif "$ipt" -S "$TUN" >/dev/null 2>&1; then
    "$ipt" -F "$TUN"
    "$ipt" -X "$TUN"
    WROTE=1
    fact note "no tunnels any more: the chain $TUN is removed"
  fi
}

# apply_family V IPT applies the firewall of address family V with backend IPT, writing only what is not in place.
apply_family() {
  local v=$1 ipt=$2 name=IPv$1 fp_fwd fp_in fp_wrk="" state_fwd state_in state_wrk=ok
  local -a fwd=() inp=() wrk=()
  mapfile -t fwd < <(fwd_rules "$v")
  mapfile -t inp < <(in_rules "$v")
  fp_fwd=$(fingerprint "${fwd[@]}")
  fp_in=$(fingerprint "${inp[@]}")
  state_fwd=$(chain_state "$ipt" "$FWD" "$fp_fwd" $((${#fwd[@]} + 1)))
  state_in=$(chain_state "$ipt" "$IN" "$fp_in" $((${#inp[@]} + 1)))
  report "$name" "$FWD" "$state_fwd"
  report "$name" "$IN" "$state_in"
  if [[ $v == 4 ]]; then
    mapfile -t wrk < <(wrk_rules)
    fp_wrk=$(fingerprint "${wrk[@]}")
    state_wrk=$(chain_state "$ipt" "$WRK" "$fp_wrk" $((${#wrk[@]} + 1)))
    report "$name" "$WRK" "$state_wrk"
    if ((TUNNELS)); then
      tun_chain "$ipt" # before FAMILY-HUB jumps to it
    fi
  fi
  if [[ $state_fwd != ok || $state_in != ok || $state_wrk != ok ]]; then
    # With --noflush, declaring a chain creates it or empties it, and nothing else in the table is touched: the
    # chains are replaced in one transaction. FAMILY-HUB-WRK is declared before FAMILY-HUB's jump to it.
    {
      printf '*filter\n:%s - [0:0]\n:%s - [0:0]\n' "$FWD" "$IN"
      if [[ $v == 4 ]]; then
        printf ':%s - [0:0]\n' "$WRK"
        printf -- '-A %s -m comment --comment "fh-firewall:%s"\n' "$WRK" "$fp_wrk"
        if ((${#wrk[@]} > 0)); then
          printf '%s\n' "${wrk[@]}"
        fi
      fi
      printf -- '-A %s -m comment --comment "fh-firewall:%s"\n' "$FWD" "$fp_fwd"
      printf '%s\n' "${fwd[@]}"
      printf -- '-A %s -m comment --comment "fh-firewall:%s"\n' "$IN" "$fp_in"
      printf '%s\n' "${inp[@]}"
      printf 'COMMIT\n'
    } | "$ipt-restore" --noflush
    WROTE=1
  fi
  hook "$ipt" "$name" DOCKER-USER "$FWD"
  hook "$ipt" "$name" INPUT "$IN"
  hook_forward "$ipt" "$name"
  if [[ $v == 4 ]] && ((!TUNNELS)); then
    tun_chain "$ipt" # once FAMILY-HUB no longer jumps to it
  fi
}

apply() {
  local entry b4 b6 verb used
  while (($# > 0)); do
    case $1 in
      --source)
        (($# >= 2)) || usage
        if is_cidr4 "$2"; then
          SOURCES4+=("$2")
        elif is_cidr6 "$2"; then
          SOURCES6+=("$2")
        else
          die "not a subnet: $2"
        fi
        shift 2
        ;;
      --iface)
        (($# >= 2)) || usage
        entry=$2
        if [[ $entry != *=* ]] || ! is_iface "${entry%%=*}"; then
          die "not NAME=CIDR: $entry"
        fi
        if is_cidr4 "${entry#*=}"; then
          IFACES4+=("$entry")
        elif is_cidr6 "${entry#*=}"; then
          IFACES6+=("$entry")
        else
          die "not a subnet: ${entry#*=}"
        fi
        shift 2
        ;;
      --dns)
        (($# >= 2)) || usage
        is_ipv4 "$2" || die "not an IPv4 address: $2"
        DNS+=("$2")
        shift 2
        ;;
      --dns-from)
        (($# >= 2)) || usage
        entry=$2
        if [[ $entry != *=* ]] || ! is_cidr4 "${entry%%=*}" || ! is_ipv4 "${entry#*=}"; then
          die "not CIDR=IP (IPv4): $entry"
        fi
        DNSFROM+=("$entry")
        shift 2
        ;;
      --worker)
        (($# >= 2)) || usage
        is_worker "$2" || die "not IP=CIDR[,IP:PORT] (IPv4): $2"
        WORKERS+=("$2")
        shift 2
        ;;
      --tun)
        TUNNELS=1
        shift
        ;;
      *) usage ;;
    esac
  done
  ((${#SOURCES4[@]} > 0)) || die "apply needs at least one IPv4 --source"
  b4=$(backend 4)
  [[ -n $b4 ]] || die "Docker's DOCKER-USER chain was not found: the firewall needs Docker's iptables firewall backend"
  b6=$(backend 6)
  if ((${#SOURCES6[@]} > 0)) && [[ -z $b6 ]]; then
    die "${SOURCES6[*]} has IPv6, but Docker's IPv6 DOCKER-USER chain was not found: enable ip6tables in the" \
      "daemon's configuration, or turn IPv6 off on that network"
  fi
  apply_family 4 "$b4"
  used=$b4
  if ((${#SOURCES6[@]} > 0)); then
    apply_family 6 "$b6"
    used="$b4, $b6"
  elif [[ -n $b6 ]] && "$b6" -S "$FWD" >/dev/null 2>&1; then
    unhook "$b6"
    WROTE=1
    fact note "no source has IPv6 any more: the IPv6 rules are removed"
  fi
  verb="in place"
  if ((WROTE)); then
    verb=applied
  fi
  printf 'fh-firewall: bridged: %s\n' "$(bridged)"
  printf 'fh-firewall: %s (%s) for %s' "$verb" "$used" "${SOURCES4[*]}${SOURCES6[*]:+ ${SOURCES6[*]}}"
  if ((${#DNS[@]} > 0)); then
    printf '; DNS open to %s' "${DNS[*]}"
  fi
  for entry in "${DNSFROM[@]}"; do
    printf '; DNS from %s open to %s' "${entry%%=*}" "${entry#*=}"
  done
  if ((${#WORKERS[@]} > 0)); then
    printf '; %d worker(s)' "${#WORKERS[@]}"
  fi
  if ((TUNNELS)); then
    printf '; with the tunnels chain %s' "$TUN"
  fi
  printf '\n'
}

remove() {
  (($# == 0)) || usage
  local v b
  local -a used=()
  for v in 4 6; do
    b=$(backend "$v")
    if [[ -n $b ]]; then
      unhook "$b"
      used+=("$b")
    fi
  done
  if ((${#used[@]} == 0)); then
    printf 'fh-firewall: nothing to remove\n'
    return 0
  fi
  printf 'fh-firewall: removed (%s)\n' "${used[*]}"
}

show() {
  (($# == 0)) || usage
  local v b pair
  for v in 4 6; do
    b=$(backend "$v")
    if [[ -z $b ]]; then
      if [[ $v == 4 ]]; then
        die "Docker's DOCKER-USER chain was not found"
      fi
      continue
    fi
    printf '# %s\n' "$b"
    for pair in "DOCKER-USER:$FWD" "INPUT:$IN" "FORWARD:$FWD"; do
      rules "$b" "${pair%%:*}" | grep -x -- "-A ${pair%%:*} -j ${pair#*:}" || true
    done
    rules "$b" "$FWD"
    rules "$b" "$IN"
    if [[ $v == 4 ]]; then
      rules "$b" "$WRK"
    fi
    rules "$b" "$TUN"
  done
}

main() {
  (($# >= 1)) || usage
  local cmd=$1
  shift
  case $cmd in
    apply) apply "$@" ;;
    remove) remove "$@" ;;
    show) show "$@" ;;
    *) usage ;;
  esac
}

# Sourced by the tests (deploy/firewall_test.go): functions only.
if [[ ${BASH_SOURCE[0]} == "$0" ]]; then
  main "$@"
fi
