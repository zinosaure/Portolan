// Runs in every page and every frame. Tells the app which videos the background noticed, and puts a few
// buttons by the one being watched: its sound, the video, a small window, the full screen.
"use strict";

const send = (message) => browser.runtime.sendNativeMessage("page", message).catch(() => {});

if (window === top) {
    send({ videos: "[]" });
    addEventListener("pageshow", ({ persisted }) => persisted && send({ videos: "[]" })); // back to a page kept as it was
    browser.runtime.onMessage.addListener(({ videos, walk: folders, probe: links }) => {
        if (videos) {
            send({ videos: JSON.stringify(videos) }); // as text: GeckoView rejects nested arrays
        }

        if (links) {
            probe();
        } else if (folders) {
            walk(JSON.parse(folders));
        }
    });
    addEventListener("load", () => {
        // A picture Android can read: not the vector ones.
        const size = (link) => Math.max(0, ...(link.getAttribute("sizes") || "").split(/\D+/).map(Number));
        const links = [...document.querySelectorAll('link[rel~="icon"], link[rel="apple-touch-icon"], link[rel="apple-touch-icon-precomposed"]')]
            .filter((link) => /^https?:/.test(link.href) && !/svg/.test(link.type + link.href))
            .sort((a, b) => size(b) - size(a));
        send({ icon: links[0]?.href ?? new URL("/favicon.ico", location.href).href });
    });
}

// The files a page links to: all that is below its own folder when it is the list of one ("Index of"), else what has the name of a
// file. For the app to fetch several at once.

const KNOWN = /\.(zip|rar|7z|tar|gz|tgz|bz2|xz|zst|iso|img|bin|exe|msi|apk|deb|rpm|dmg|appimage|jar|mp4|m4v|mkv|webm|avi|mov|wmv|flv|mpe?g|ts|mp3|m4a|aac|flac|ogg|opus|wav|pdf|epub|cb[rz]|docx?|xlsx?|pptx?|od[tsp]|csv|srt|vtt|jpe?g|png|gif|webp|svg|torrent|r\d\d|\d{3})$/i;
const MOST_FILES = 3000, MOST_FOLDERS = 1000, MOST_DEEP = 12;

/** What an address or a header means: in UTF-8, or else letter by letter, as older sites write. */
function read(coded) {
    try {
        return decodeURIComponent(coded);
    } catch {
        return unescape(coded);
    }
}

/** Of this page, or of another one that was read without being shown: its links then begin at its own address. */
function linked(page, from) {
    const heading = page.title + " " + (page.querySelector("h1")?.textContent ?? "");
    const index = /index of|directory listing|listing of|r[eé]pertoire/i.test(heading);
    const here = new URL(".", from).href;
    const found = new Map();

    for (const link of page.querySelectorAll("a[href]")) {
        let address;

        try {
            address = new URL(link.getAttribute("href"), page === document ? page.baseURI : from);
        } catch {
            continue;
        }

        if (!/^https?:$/.test(address.protocol) || found.size >= MOST_FILES) {
            continue;
        }
        address.hash = "";
        const path = address.pathname, folder = path.endsWith("/"), last = path.split("/").at(folder ? -2 : -1);
        const below = index && address.href.startsWith(here) && address.href !== here && !address.search && last !== "";

        if (!last || (!below && (folder || !KNOWN.test(last)))) {
            continue;
        }
        // What the list says after the name: its date and its size.
        const row = link.closest("tr");
        const about = index ? (row ? row.textContent.replace(link.textContent, "") : link.nextSibling?.nodeType === 3 ? link.nextSibling.data : "") : "";
        found.set(address.href, { url: address.href, name: read(last), folder, about: about.replace(/\s+/g, " ").trim().slice(0, 60) });
    }

    return [...found.values()];
}

// Words of a link that does something rather than leads somewhere. Asking about it could do that.
const ACTS = /(^|[^a-z])(log[-_\s]*(out|off)|sign[-_\s]*(out|off)|d[eé]conn(exion|ecter|ect)|d[eé]s(abonn|inscri)\w*|delete|remove|supprimer|unsubscribe|cancel|annuler|add[-_\s]*to|ajouter)([^a-z]|$)/i;
const ACTS_ALONE = /(^|[/?&;=])(cart|panier|vote|like|report)([/?&;=.]|$)/i; // titles have these too: only a whole part of the address, or all that a link says
const PAGES = /\.(html?|php\d?|aspx?|jsp|cgi)$/i;
const GIVES = /down-?load|t[eé]l[eé]charg|attach|\b(get|files?|dl)\w*\.(php\d?|aspx?|jsp|cgi)\b/i; // a file, even when its address ends like that of a page
const MOST_ASKED = 200; // at once: some sites shut out who asks more
const ENDS = { "application/zip": "zip", "application/pdf": "pdf", "application/epub+zip": "epub", "application/x-7z-compressed": "7z", "application/vnd.rar": "rar",
    "application/x-iso9660-image": "iso", "application/x-bittorrent": "torrent", "audio/mpeg": "mp3", "audio/mp4": "m4a", "audio/ogg": "ogg", "audio/flac": "flac",
    "video/mp4": "mp4", "video/webm": "webm", "video/x-matroska": "mkv", "image/jpeg": "jpg", "image/png": "png", "image/webp": "webp", "image/gif": "gif" };

/** What this address leads to: a file, false for a page, null when it does not open. Text: what its link says. */
async function learn(url, text) {
    const ask = async (method) => {
        const stop = new AbortController(), late = setTimeout(() => stop.abort(), 10_000);

        try {
            const response = await fetch(url, { method, credentials: "include", signal: stop.signal });
            const header = (name) => response.headers.get(name) ?? "";

            return { ok: response.ok, url: response.url, type: header("content-type").split(";")[0].trim().toLowerCase(), size: Number(header("content-length")) || 0, given: header("content-disposition") };
        } finally {
            clearTimeout(late);
            stop.abort(); // only what comes before the file was wanted
        }
    };

    try {
        let said = await ask("HEAD");

        if (!said.ok) { // sites that only know how to give, and addresses signed for nothing else
            said = await ask("GET");
        }

        if (!said.ok) {
            return null;
        }

        if (!/^attachment/i.test(said.given) && (!said.type || /^(text\/html|application\/xhtml)/.test(said.type))) {
            return false;
        }
        const [, coded] = said.given.match(/filename\*=(?:[\w-]*'[^']*')?([^;]+)/i) ?? [], [, plain] = said.given.match(/filename="?([^";]+)/i) ?? [];
        const last = read(new URL(said.url).pathname.split("/").pop()), end = "." + ENDS[said.type];
        const called = (text || last || "file").replace(/[\\/:*?"<>|]/g, " ").slice(0, 80).trim();
        // A header arrives one byte for each letter, whatever it was written in.
        const name = read(coded ?? escape(plain ?? "")) || (KNOWN.test(last) ? last : called + (ENDS[said.type] && !called.toLowerCase().endsWith(end) ? end : ""));

        return { url, name, type: said.type, size: said.size, about: text.slice(0, 60) };
    } catch {
        return null; // no answer, or not for a page
    }
}

const answers = new Map(); // address -> what was learnt of it: the next turn goes on from there

/**
 * The links that do not say what they lead to: the site is asked about each, as the page would, without taking anything. Not about those that could do
 * something, nor those that look like pages, and it says how many these are.
 */
async function probe() {
    const turn = ++walks;
    const sure = linked(document, location.href), known = new Set(sure.map(({ url }) => url)), links = new Map();

    for (const link of document.querySelectorAll("a[href]")) {
        const { protocol, href, pathname, search, hash, origin, title, ariaLabel } = link;

        if (!/^https?:$/.test(protocol) || (hash && origin === location.origin && pathname === location.pathname)) {
            continue;
        }
        const url = href.replace(/#.*/, ""), text = link.textContent.replace(/\s+/g, " ").trim();
        // A picture, a title and a button often lead to the same place: the first words name it, and any of them can say that it does something.
        const { called, words } = links.get(url) ?? { words: read(pathname + search) };

        if (!known.has(url)) {
            links.set(url, { url, called: called || text, words: [words, text, title, ariaLabel].join("/"), page: pathname === "/" || PAGES.test(pathname) });
        }
    }
    const asked = [...links.values()].filter(({ url, words, page }) => !ACTS.test(url + words) && !ACTS_ALONE.test(words) && (!page || GIVES.test(words)));
    const next = [...new Set([...asked.filter(({ words }) => GIVES.test(words)), ...asked])].filter(({ url }) => !answers.has(url)); // the likeliest first
    const now = next.splice(0, MOST_ASKED), all = asked.length - next.length;
    const tell = (end) => {
        const learnt = asked.filter(({ url }) => answers.has(url)).map(({ url }) => answers.get(url)), files = learnt.filter(Boolean);

        if (turn === walks) {
            send({ walked: files.length, folders: learnt.length, all, ...(end && { shut: learnt.filter((one) => one === null).length, left: links.size - asked.length, more: next.length,
                found: JSON.stringify([...sure, ...files]) }) }); // the sure ones too: some may have come since the app was told
        }
    };
    await Promise.all(Array.from({ length: 6 }, async () => {
        while (now.length && turn === walks) {
            const { url, called } = now.shift();
            answers.set(url, await learn(url, called));
            tell();
        }
    }));
    tell(true);
}

let walks = 0; // the last one begun: the ones before stop

/** All the files below these folders, by the lists of the site, read as the page would. Tells how far it is. */
async function walk(folders) {
    const turn = ++walks;
    const files = [], seen = new Set(), next = folders.map(({ url, name }) => ({ url, dir: name }));
    let missed = 0;

    while (next.length && files.length < MOST_FILES && seen.size < MOST_FOLDERS) {
        const lists = await Promise.all(next.splice(0, 4).map(async ({ url, dir }) => {
            if (seen.has(url)) {
                return [];
            }
            seen.add(url);

            try {
                const response = await fetch(url, { credentials: "same-origin" });

                if (!response.ok || !/html/i.test(response.headers.get("content-type") ?? "")) {
                    throw new Error("not a list");
                }

                return linked(new DOMParser().parseFromString(await response.text(), "text/html"), response.url).map((one) => ({ ...one, dir }));
            } catch {
                missed++;

                return [];
            }
        }));

        if (turn !== walks) {
            return;
        }

        for (const { folder, ...one } of lists.flat()) {
            if (!folder) {
                files.push(one);
            } else if (one.dir.split("/").length < MOST_DEEP) { // a link can lead to where it is itself
                next.push({ url: one.url, dir: `${one.dir}/${one.name}` });
            }
        }
        send({ walked: files.length, folders: seen.size });
    }
    send({ walked: files.length, folders: seen.size, missed, more: next.length > 0 || files.length > MOST_FILES, found: JSON.stringify(files.slice(0, MOST_FILES)) });
}

if (window === top) {
    let told = "[]", pause = 0, soon = 0;
    // What scripts add, take away or lead elsewhere. One change is enough to hear until the list is made again: some pages never stop.
    const changes = new MutationObserver(() => {
        changes.disconnect();
        soon = setTimeout(tellFiles, pause);
    });
    const tellFiles = () => {
        clearTimeout(soon);
        const began = performance.now(), files = JSON.stringify(linked(document, location.href));

        if (files !== told) {
            told = files;
            send({ files }); // as text: GeckoView rejects nested arrays
        }
        pause = 1000 + 50 * (performance.now() - began); // thousands of links take a moment: never more than a fiftieth of the time
        changes.observe(document, { subtree: true, childList: true, attributeFilter: ["href"] });
    };
    tellFiles();
    document.addEventListener("DOMContentLoaded", tellFiles);
    addEventListener("pageshow", ({ persisted }) => persisted && send({ files: told }));
}

// The buttons

const SHAPES = {
    sound: "M9 17V5l9-2v6M9 17a3 2.5 0 1 1-6 0a3 2.5 0 0 1 6 0zM17.5 12v8M14 16.8l3.5 3.5l3.5-3.5",
    video: "M12 3v12M7 10.5l5 5l5-5M4 16v4.5h16V16",
    small: "M4 9V4h5M4 4l6.5 6.5M13 5h7v6M4 13v6h6M13.5 14.5H20V20h-6.5z",
    full: "M4 9V4h5M15 4h5v5M20 15v5h-5M9 20H4v-5",
    close: "M5.5 5.5l13 13M18.5 5.5l-13 13",
};

// The same element often plays an advert, then the film: what is known of it goes with what it played.
let panel = null; // { host, media, names }
const dismissed = new WeakMap(); // media -> what it played when its buttons were closed
const locked = new WeakMap(); // the same, when that was under a digital lock

const make = (tag, style, parent) => {
    const element = document.createElementNS(tag === "svg" || tag === "path" ? "http://www.w3.org/2000/svg" : "http://www.w3.org/1999/xhtml", tag);
    Object.assign(element.style, style); // never as text: the page may forbid it
    parent.append(element);

    return element;
};

function show(media) {
    const film = media instanceof HTMLVideoElement && media.videoWidth > 0;
    const wanted = locked.get(media) === media.currentSrc ? ["small", "full"] : ["sound", "video", "small", "full"];
    const names = [...wanted.filter((name) => film || name === "sound"), "close"];

    if (panel?.media === media && panel.names === names.join()) {
        return;
    }
    hide();
    // Pages made for a computer are shown reduced: the buttons keep the size of a finger.
    const unit = window === top ? Math.max(1, innerWidth / screen.width) : 1;
    const px = (value) => `${value * unit}px`;
    const host = make("div", { all: "initial", position: "fixed", zIndex: "2147483647", left: "0", top: "0" }, document.documentElement);
    const row = make("div", {
        display: "flex", alignItems: "center", gap: px(2), padding: `${px(3)} ${px(5)}`, borderRadius: px(16),
        background: "rgba(38,40,50,.94)", boxShadow: "0 2px 10px rgba(0,0,0,.35)",
    }, host.attachShadow({ mode: "closed" }));

    for (const name of names) {
        const button = make("button", {
            all: "initial", width: px(44), height: px(42), display: "flex", alignItems: "center", justifyContent: "center", cursor: "pointer",
        }, row);
        button.setAttribute("aria-label", browser.i18n.getMessage(name));
        const icon = make("svg", { width: px(25), height: px(25) }, button);
        icon.setAttribute("viewBox", "0 0 24 24");
        const path = make("path", { fill: "none", stroke: "#fff", strokeWidth: "1.9", strokeLinecap: "round", strokeLinejoin: "round" }, icon);
        path.setAttribute("d", SHAPES[name]);
        button.addEventListener("click", (event) => {
            event.stopPropagation();

            if (event.isTrusted) {
                act(name, media); // a finger, not a script of the page
            }
        });
    }

    for (const kind of ["pointerdown", "mousedown", "touchstart", "touchend"]) {
        host.addEventListener(kind, (event) => event.stopPropagation(), { passive: true });
    }
    panel = { host, media, names: names.join(), clock: setInterval(place, 250) };
    addEventListener("scroll", place, { passive: true, capture: true });
    place();
}

function hide() {
    if (!panel) {
        return;
    }
    clearInterval(panel.clock);
    removeEventListener("scroll", place, { capture: true });
    panel.host.remove();
    panel = null;
}

/** Just under the video, on its right. Inside its top when there is no room below, as in the frame of a player. */
function place() {
    const { host, media } = panel;

    if (!media.isConnected && media instanceof HTMLVideoElement) {
        return hide();
    }
    const around = media.getBoundingClientRect(), own = host.getBoundingClientRect();
    const seen = around.width > 0 && around.height > 0;
    const away = seen && (around.bottom < 0 || around.top > innerHeight);
    host.style.visibility = document.fullscreenElement || away ? "hidden" : "visible";
    const margin = 8;
    let x = innerWidth - own.width - margin, y = innerHeight - own.height - margin;

    if (seen) {
        x = Math.min(around.right, innerWidth) - own.width - margin;
        y = around.bottom + margin;

        if (y + own.height > innerHeight) {
            y = Math.max(around.top, 0) + margin;
        }
    }
    host.style.transform = `translate(${Math.max(margin, x)}px, ${Math.max(margin, y)}px)`;
}

async function act(name, media) {
    if (name === "close") {
        dismissed.set(media, media.currentSrc);
        hide();

        return;
    }

    if (name === "sound" || name === "video") {
        // Inside a frame, its own address is the player's: better than the page around for finding the video.
        send({ act: name, page: location.href, from: document.referrer, src: media.currentSrc, title: document.title, inside: window !== top,
            seconds: lasting(media) });

        return;
    }

    try {
        const controls = media.controls;
        media.controls = true;
        await media.requestFullscreen();
        document.addEventListener("fullscreenchange", () => (media.controls = controls), { once: true });

        if (name === "small") {
            send({ act: "small", width: media.videoWidth, height: media.videoHeight });
        }
    } catch {
        send({ act: "refused" });
    }
}

// How long, or 0 when nothing tells.
const lasting = (media) => (Number.isFinite(media.duration) ? media.duration : 0);

// What is being watched: not the silent loops that decorate a page.

const watched = (media) =>
    media.readyState > 0 && !media.paused && !media.loop && !media.muted && media.volume > 0 && !(media.duration < 10) && dismissed.get(media) !== media.currentSrc;

function look({ target }) {
    if (!(target instanceof HTMLMediaElement)) {
        return;
    }
    setTimeout(() => {
        if (!watched(target)) {
            return;
        }
        show(target);
        // Gecko plays some lists by itself, out of sight of the background: the address is all there is.
        send({ playing: true, src: target.currentSrc, page: location.href, seconds: lasting(target) });
    }, 800);
}

for (const kind of ["play", "playing", "volumechange", "loadedmetadata"]) {
    document.addEventListener(kind, look, true);
}
document.addEventListener("encrypted", ({ target }) => {
    locked.set(target, target.currentSrc);

    if (panel?.media === target) {
        hide();
    }
    send({ protected: true });
}, true);
