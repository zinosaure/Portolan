# The two VPNs

Both are optional, and do different things. Each time you open the browser of the app, it asks which way to go out:

| Tile | Sites see | Needs |
| --- | --- | --- |
| **No VPN** | the network the phone is on | nothing |
| **Home** (WireGuard) | your home | a way into your home: below, or a WireGuard you have |
| **Gluetun** | a country you pick | an account with a VPN provider |

Without either, it asks nothing. The choice holds until you have been away from the browser for half an hour, and "VPN for browsing", in the menu of
the browser, changes it at any time. The screen of the tabs shows it too.

**The downloads go the way of the page they come from**: with Gluetun, the server fetches them through Gluetun too, and so does the
phone when it saves a file itself. With the two others, the server fetches them from your home, where it is.

**A VPN that stops closes the way.** Nothing goes out by the ordinary one by itself: the app asks again.

## Home: WireGuard

If you already have a WireGuard at home, make a profile for the app and put it in `.data/vpn.conf`. Every paired phone
receives the same one, so use only one phone at a time that way: two would cut each other off.

Otherwise Portolan can have its own, with a profile for each phone. In `.env`:

```sh
WIREGUARD_ADDRESS=home.example.com    # a name, or the public address of your home
WIREGUARD_PORT=51820
WIREGUARD_PHONES=3
```

Then `./launch.sh`, and forward port **51820 in UDP** from your router to this computer. The phones learn their profile the next time they
reach the server and open the browser: do it once at home.

The VPN carries Portolan alone, not the other apps of the phone. It leads to everything on your local network, as if the phone were
there. At home, the tile needs no tunnel and starts none.

**A lost phone**: remove it from the pairing page, then have new profiles made. The other phones receive theirs the next time they are at home.

```sh
docker exec portolan-wireguard sh -c 'rm -r /config/peer* /config/wg_confs/wg0.conf'
docker restart portolan-wireguard
```

## Another country: Gluetun

[Gluetun](https://github.com/passteque/gluetun) connects to the VPN providers: ProtonVPN, Mullvad, NordVPN and many others.

```sh
cp gluetun.env.example gluetun.env    # then fill in your provider
./launch.sh
```

**Give it a key of its own.** With WireGuard, a key that is used in two places at once works in neither. Your provider makes as many as your
plan allows.

There is **one country at a time**, for all the phones and all the downloads. Changing it cuts what goes on through it for a few seconds; the
downloads resume.

Phones reach it through the local address of the server only. Away from home, the app turns WireGuard on by itself first, then goes through
Gluetun: without a way home, it does not work from outside.

**If you have a Gluetun already**, turn on its HTTP proxy (`HTTPPROXY=on`) and give its control server a key, then in `.env`:

```sh
PORTOLAN_GLUETUN=http://192.0.2.10:8000
PORTOLAN_GLUETUN_KEY=...
PORTOLAN_GLUETUN_PROXY=192.0.2.10:8888
```

The app changes the country of that one too, for all that goes through it.

**Several of them**, each with its provider or its account: give them names, and their keys in the same order. The phone lists them all.

```sh
PORTOLAN_GLUETUN=Films=http://192.0.2.20:8000,Travels=http://192.0.2.21:8000
PORTOLAN_GLUETUN_KEY=the-key-of-the-first,the-key-of-the-second
```

To stop, delete `gluetun.env`, or empty `WIREGUARD_ADDRESS`, and run `./launch.sh` again.
