# Friends

Two Portolan can show each other folders. Each owner chooses which ones, and what the other may do there. No account, and nobody in the
middle: the two servers speak to each other directly.

## Meeting

1. In the app: Settings, Friends, **Invite a friend**. Choose the folders and the rights, then send the invitation: an address and six digits,
   good for one friend and for one hour.
2. Your friend opens Settings, Friends, **I was invited**, pastes the message, and chooses what to share with you, now or later.

Their folders are then among yours in Files, under "Friends". You can look, play films, search, and copy to your own folders: the copy is done by the
servers, and goes on with the phone turned off.

## The rights, for each folder

| Right | Your friend can |
| --- | --- |
| **Read only** (the default) | look, play and copy |
| **Add files** | the same, and put new files and folders in it |
| **Change and delete** | the same, and rename or delete; what is deleted goes to your trash |

You can change them, or take a folder back, at any time: it counts at once. Removing a friend erases the keys on both sides. What was copied stays.

Your friend never sees the rest of the folder's place, hidden files, or protected folders, not even their names. They do not know your phones either:
your server asks theirs on their behalf. `.data/journal.log` tells what each friend opened and changed.

## Finding each other

The servers need to reach each other. Your server gives its public address (`PORTOLAN_PUBLIC`), or the local one without it. An address
that a friend's server announces is only tried on the internet, never on your own network. On the same network or the same VPN, type it yourself: "What I
share", at the bottom.

If only one of the two can be reached from outside, only its folders show.

A proxy such as Cloudflare limits video on its free plan: copying a film first works better than watching it from there.
