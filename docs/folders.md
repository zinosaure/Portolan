# Your folders

The phones see what you mount, and nothing else. One line for each folder, in `docker-compose.override.yaml`:

```yaml
services:
    portolan:
        volumes:
            - "/home/me/Downloads:/browsable/Downloads"
            - "/mnt/disk/films:/browsable/Films"          # they may change it
            - "/home/me/photos:/readonly/Photos:ro"       # they may only look at it
```

Then `./launch.sh`. The last part of the path is the name shown in the app.

**The owner matters.** Portolan reads and writes as the account of `PUID` and `PGID`. A folder it may not write to is
left out of the list. That is also what happens to a disk that is not mounted: Docker makes an empty folder in its
place, owned by root, and Portolan does not fill it.

**The real paths.** `PORTOLAN_HOST_PATHS=Films=/mnt/disk/films,Downloads=/home/me/Downloads` in `.env` lets the app show
and copy the path of a file as it is on your computer.

**The list.** Your home folder comes first, then the others by name. A folder that is inside another one you share, with nothing more to do there, is not listed a second
time: downloads and favourites that point at it still work. Under each name is the kind of disk it is on (NVMe SSD, SATA HDD, USB, network...), when Linux knows it.

**Moving within a disk takes no time**, even between two folders shared separately, when one of them is inside the other or both are inside a third
one: Docker keeps them apart, and Portolan goes through the one that holds both. From one disk to another it is a copy, among the transfers, and the
original leaves once the whole copy is on the disk. After a cut it goes on where it stopped, and what was there is then read again and compared.

## The trash

What is deleted waits 30 days (`PORTOLAN_TRASH_DAYS`), then goes for good: the server looks every hour. The app shows one trash,
whatever the folder it came from.

Each shared folder hides its own on its disk (`.portolan-trash`). Deleting takes no time, since nothing moves to another
disk, but **that disk only gets the room back once the trash is emptied**.

You can give one more folder for it, for what is on its disk and for what the others cannot keep:

```yaml
services:
    portolan:
        volumes:
            - "/mnt/disk/trash:/trash"
```

It may be inside a folder you share: it is hidden there. Make it yourself first, with the account of `PUID`: Docker would give it to root, and
Portolan would not start.

## Folders behind a code

On the pairing page, set up the one-time codes with an authenticator app. Then, in the app: the menu of a folder,
"Protect with a code". The code opens the protected folders for ten minutes after their last use. The mark is a file
named `.pinprotected` in the folder: you can also put it there yourself.

## Hidden files

What begins with a dot is not shown, not served, and stays out of the zips. `PORTOLAN_HIDDEN=on` in `.env`, then `./launch.sh`, allows it: the menu of a folder then has
"Hidden files", and each phone chooses.

Think of what that opens. A phone can then read and **change** the settings of your programs, some of which your computer obeys when you sign in (`.bashrc`,
`.config/autostart`...): whoever holds a paired and unlocked phone can go further than your files. Leave it off if you only want your films.

These stay closed all the same, since they are only there to hold keys and passwords:
`.ssh .gnupg .pki .password-store .aws .azure .kube .docker .android .mozilla .thunderbird .env .netrc .pgpass .my.cnf .git-credentials .claude.json`. So do the histories of
commands (`.bash_history`...), where passwords are often typed, and what Portolan keeps for itself, wherever it is. No list can be complete: many programs keep their passwords in `.config` or `.local`. Cover those folders, as below.

Friends never see hidden files, and nothing hidden goes to a cloud.

## Sharing your home folder

It works, but think of what is in it. Hidden files are not served unless you ask for it, and they can also be hidden from Portolan itself,
in case it is broken into:

```yaml
services:
    portolan:
        volumes:
            - "/home/me:/browsable/Home"
        tmpfs:
            - /browsable/Home/.ssh:ro
            - /browsable/Home/.gnupg:ro
            - /browsable/Home/.config:ro
            - /browsable/Home/.local:ro
            - /browsable/Home/Portolan:ro # where you installed it: a phone could change launch.sh
```

This holds for folders. A single file covered in the same way (`/dev/null:/browsable/Home/.secret:ro`) loses its cover as soon as a program replaces it on your
computer, as many do when they save: until Portolan is started again, it is only refused because it is hidden. Better not to share a folder that has such files.
