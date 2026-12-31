// GeckoView gives the app the address of a download, never the cookies that go with it. This extension
// remembers the headers of recent navigations and hands them over when the app asks for one. It also
// notices the videos of a page, for the app to offer them.
"use strict";

const LIMIT = 100;
const requests = new Map(); // url -> { method, headers }

browser.webRequest.onSendHeaders.addListener(
    ({ url, method, type, tabId, requestHeaders }) => {
        if (type === "main_frame") {
            videos.delete(tabId);
        }
        requests.delete(url);
        requests.set(url, { method, headers: requestHeaders.map(({ name, value }) => [name, value]) });

        if (requests.size > LIMIT) {
            requests.delete(requests.keys().next().value);
        }
    },
    { urls: ["http://*/*", "https://*/*"], types: ["main_frame", "sub_frame", "object", "other"] },
    ["requestHeaders"]
);

// The proxy of a server, when the pages go out through its Gluetun, asks who one is. Only the app knows.
const shown = new Map(); // request -> how many times it was

browser.webRequest.onAuthRequired.addListener(
    async ({ requestId, isProxy, challenger }) => {
        if (!isProxy) {
            return {}; // a site asks: that one is for the person
        }
        const times = shown.get(requestId) ?? 0;
        shown.set(requestId, times + 1);
        const pass = times > 1 ? "" : await browser.runtime
            .sendNativeMessage("bridge", { host: challenger.host, port: challenger.port, again: times > 0 }).catch(() => "");

        return pass ? { authCredentials: JSON.parse(pass) } : { cancel: true };
    },
    { urls: ["<all_urls>"] },
    ["blocking"]
);

for (const end of [browser.webRequest.onCompleted, browser.webRequest.onErrorOccurred]) {
    end.addListener(({ requestId }) => shown.delete(requestId), { urls: ["<all_urls>"] });
}

// Videos, and sounds: a file the page plays, or a list of pieces (HLS, or DASH, which only the tool of a server reads). A list of lists
// hides those it names, or one video would show once for each quality. How long each lasts tells the film from the advert
// before it.
const MOST = 40;
const videos = new Map(); // tab -> { found: Map(url -> video), parts: Map(url -> the list that names it) }

function notice(tabId, url, video) {
    if (!videos.has(tabId)) {
        videos.set(tabId, { found: new Map(), parts: new Map() });
    }
    const { found } = videos.get(tabId);

    if (found.has(url)) {
        return;
    }
    found.set(url, { url, ...video });

    if (found.size > MOST) {
        found.delete(found.keys().next().value);
    }
}

const list = (tabId) => {
    const seen = videos.get(tabId);

    return seen ? [...seen.found.values()].filter(({ url }) => !seen.parts.has(url)).reverse() : [];
};

const tell = (tabId) =>
    browser.tabs.sendMessage(tabId, { videos: list(tabId) }, { frameId: 0 }).catch(() => {}); // no page there yet

/** Seconds, from "PT1H50M23.4S". */
function lasting(text) {
    const [, hours, minutes, seconds] = text.match(/mediaPresentationDuration="PT(?:([\d.]+)H)?(?:([\d.]+)M)?(?:([\d.]+)S)?"/) ?? [];

    return (Number(hours) || 0) * 3600 + (Number(minutes) || 0) * 60 + (Number(seconds) || 0);
}

function readList({ requestId, tabId, url }, page) {
    const filter = browser.webRequest.filterResponseData(requestId);
    const decoder = new TextDecoder();
    let text = "";
    filter.ondata = ({ data }) => {
        if (text.length < 4 << 20) {
            text += decoder.decode(data, { stream: true });
        }
        filter.write(data);

        // Some sites give their lists another name and another type: only the beginning tells.
        if (text.length > 1000 && !/^\s*(#EXTM3U|<\?xml|<MPD)/.test(text)) {
            text = "";
            filter.disconnect();
        }
    };
    filter.onstop = () => {
        if (/^\s*(<\?xml[^>]*>\s*(<!--.*?-->\s*)*)?<MPD/s.test(text)) {
            notice(tabId, url, { site: true, page, seconds: lasting(text) });
            tell(tabId);
        } else if (text.trimStart().startsWith("#EXTM3U") && !/METHOD=SAMPLE-AES/.test(text)) {
            const seconds = [...text.matchAll(/^#EXTINF:([\d.]+)/gm)].reduce((sum, [, one]) => sum + Number(one), 0);
            notice(tabId, url, { stream: true, page, seconds });
            const { found, parts } = videos.get(tabId);
            const whole = found.get(parts.get(url));

            if (whole && seconds > 0) {
                whole.seconds = seconds;
            }

            if (text.includes("#EXT-X-STREAM-INF")) {
                const named = [...text.matchAll(/^[^#\s].*$/gm)].map(([line]) => line.trim());

                for (const [, address] of text.matchAll(/URI="([^"]+)"/g)) {
                    named.push(address);
                }

                for (const address of named) {
                    try {
                        parts.set(new URL(address, url).href, url);
                    } catch {}
                }
            }
            tell(tabId);
        }
        filter.close();
    };
    filter.onerror = () => {};
}

browser.webRequest.onHeadersReceived.addListener(
    (details) => {
        const { tabId, url, type, statusCode, documentUrl, originUrl, responseHeaders } = details;

        if (tabId < 0 || (statusCode !== 200 && statusCode !== 206)) {
            return;
        }
        const header = (wanted) => responseHeaders.find(({ name }) => name.toLowerCase() === wanted)?.value ?? "";
        const kind = header("content-type").toLowerCase();
        const page = documentUrl || originUrl || "";

        const path = new URL(url).pathname;
        const heard = /\.(mp3|m4a|aac|ogg|oga|opus|flac|wav)$/i.test(path); // many sites have no type for some of these

        if (/mpegurl|dash\+xml/.test(kind) || /\.(m3u8|mpd)$/i.test(path)) {
            readList(details, page);
        } else if (type === "media" && (kind.startsWith("video/") || /octet-stream|^$/.test(kind) && !heard || /\.(mp4|m4v|webm|mkv|mov)$/i.test(path))) {
            const size = Number(header("content-range").split("/")[1] || header("content-length")) || 0;

            if (size > 0 && size < 1e6) {
                return; // a moving picture, not a video
            }
            notice(tabId, url, { stream: false, page, size, type: kind.split(";")[0] });
            tell(tabId);
        } else if (type === "media" && (kind.startsWith("audio/") || heard)) {
            const size = Number(header("content-range").split("/")[1] || header("content-length")) || 0;

            if (size > 0 && size < 2e5) {
                return; // the noise of a button
            }
            notice(tabId, url, { sound: true, page, size, type: kind.split(";")[0] });
            tell(tabId);
        } else if (type !== "media" && /^(text\/plain|text\/xml|application\/xml|(application|binary)\/octet-stream|$)/.test(kind)
            && !(Number(header("content-length")) > 4e6)) {
            readList(details, page);
        }
    },
    { urls: ["http://*/*", "https://*/*"], types: ["media", "xmlhttprequest", "other"] },
    ["blocking", "responseHeaders"]
);

browser.tabs.onRemoved.addListener((tabId) => videos.delete(tabId));

// For a link the user downloads without opening it: what the browser would send.
async function wouldSend(url, page, secret, video) {
    const cookies = await browser.cookies.getAll({
        url,
        firstPartyDomain: null,
        partitionKey: {},
        storeId: secret ? "firefox-private" : "firefox-default",
    });
    const headers = [["User-Agent", navigator.userAgent]];

    if (cookies.length) {
        headers.push(["Cookie", cookies.map(({ name, value }) => `${name}=${value}`).join("; ")]);
    }
    // As the default referrer policy does: the full address stays within the site.
    if (/^https?:/.test(page) && !(page.startsWith("https:") && url.startsWith("http:"))) {
        const { origin } = new URL(page);
        const same = origin === new URL(url).origin;
        headers.push(["Referer", same ? page.split("#")[0] : origin + "/"]);

        if (video && !same) {
            headers.push(["Origin", origin]); // a script of the page asks for these
        }
    }

    return { method: "GET", headers };
}

function connect() {
    const port = browser.runtime.connectNative("bridge");
    port.onMessage.addListener(async ({ id, url, link, page, secret, video, walk, probe }) => {
        if (walk) { // the page itself reads the lists of its site, with its own session
            const here = new URL(page).href; // the app has the name of a site with its accents, the engine without
            const all = (await browser.tabs.query({})).filter((one) => one.incognito === secret), same = all.filter((one) => one.url === here);
            // Several tabs can have this address: it is about the one on screen. None is after a crash: the last is the one that was opened again.
            const tab = same.find((one) => one.active) ?? same.at(-1) ?? all.find((one) => one.active);
            browser.tabs.sendMessage(tab?.id ?? -1, { walk, probe }, { frameId: 0 }).catch(() => {});

            return;
        }
        const request = link ? await wouldSend(url, page, secret, video).catch(() => null) : requests.get(url);
        // As text: GeckoView rejects nested arrays in a message.
        port.postMessage({ id, request: request ? JSON.stringify(request) : "" });
    });
    port.onDisconnect.addListener(() => setTimeout(connect, 500));
}
connect();
