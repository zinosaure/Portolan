# From outside your home

A phone knows a server by two addresses, in `.env`. One is enough, and it tries the first one first:

```sh
PORTOLAN_LOCAL=http://192.0.2.10:8096            # at home, and through a VPN
PORTOLAN_PUBLIC=https://portolan.example.com     # from anywhere, through a proxy
```

Paired phones learn a new address by themselves the next time they reach the server. The terminal of the app goes
through SSH: **only the local address will do for it**, never the public one.

## Through a VPN: the simplest

With a VPN to your home (WireGuard, Tailscale…), the phone is at home, and the first address is enough. Films play best
this way.

Android accepts one VPN at a time. If yours is limited to certain apps, add Portolan to them.

**A VPN inside the app**, for Portolan alone: with the WireGuard you have, or with one that Portolan brings. See [vpn.md](vpn.md).

## The terminal

It opens a session on the computer itself, not in the container, with an account of that computer: its SSH server has to be on (on Debian
and Ubuntu, `sudo apt install openssh-server`). The phone connects to it directly, at the local address: nothing of it passes through
Portolan, and port 22 never has to be open to the internet. `PORTOLAN_SSH` gives another address or port, or `off` turns it off.

A password typed wrong counts once. If fail2ban or the like watches SSH, leave out your own network, or one of your phones ends up banned.

## Through a public address

Put a reverse proxy with HTTPS in front of port **8096**, and only that one. Turn off its caching, and its "block
exploits" filters if it has some: the requests are encrypted, and look like nothing they know.

The exchanges are encrypted by the app in any case, so the proxy, or a service such as Cloudflare, sees that something
passes but not what. Cloudflare's terms limit video on its free plan: the app warns before playing a film that way.

**Never publish port 8097**, the pairing page. It answers 404 to what comes from outside or through a proxy.

## Banning with fail2ban

The pairing page writes each failed sign-in in `logs/sign-ins.log`, in its data folder:

```
2026-12-30T10:15:02+01:00 sign-in refused from 192.0.2.50
```

```ini
# filter.d/portolan.conf
[Definition]
failregex = sign-in refused from <HOST>$

# jail.d/portolan.conf
[portolan]
enabled = true
filter = portolan
logpath = /path/to/data/logs/sign-ins.log
maxretry = 10
findtime = 10m
# The addresses that must never be banned are those of ignoreip, not what the DNS of a box believes.
ignoreself = false
bantime = 10m
bantime.increment = true
bantime.maxtime = 1d
# A port that Docker publishes is forwarded: a ban in INPUT, the default, would do nothing.
banaction = iptables-allports
chain = DOCKER-USER
```

The addresses are those of your own home: a permanent ban would one day be yours. Those who come through a VPN often share
the address of the server or of Docker: leave it out with `ignoreip`.
