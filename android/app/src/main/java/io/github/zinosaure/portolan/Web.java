package io.github.zinosaure.portolan;

import android.net.Uri;

import androidx.media3.common.C;
import androidx.media3.common.PlaybackException;
import androidx.media3.datasource.BaseDataSource;
import androidx.media3.datasource.DataSourceException;
import androidx.media3.datasource.DataSpec;
import androidx.media3.datasource.HttpDataSource;

import org.json.JSONObject;

import java.io.IOException;
import java.io.InputStream;
import java.net.HttpURLConnection;
import java.net.URL;
import java.util.Iterator;
import java.util.Map;
import java.util.TreeMap;
import java.util.TreeSet;
import java.util.regex.Matcher;
import java.util.regex.Pattern;

/** Fetches from this phone what a page shows, the way its browser would. What a server does is in server/fetch.go. */
final class Web {
    private static final Pattern EXTENDED_NAME = Pattern.compile("filename\\*\\s*=\\s*[^']*'[^']*'([^;]+)", Pattern.CASE_INSENSITIVE);
    private static final Pattern NAME = Pattern.compile("filename\\s*=\\s*(?:\"([^\"]*)\"|([^;]+))", Pattern.CASE_INSENSITIVE);
    private static final Pattern RESOLUTION = Pattern.compile("RESOLUTION=(\\d+)x(\\d+)");

    private final URL origin;
    private final Exits.Route route;
    private final Map<String, String> headers = new TreeMap<>(String.CASE_INSENSITIVE_ORDER);

    /** The headers are those the browser sent to this address, or would send. */
    Web(String origin, JSONObject sent, Exits.Route route) throws IOException {
        this.origin = new URL(origin);
        this.route = route;

        for (Iterator<String> names = sent.keys(); names.hasNext(); ) {
            String name = names.next();

            if (name.matches("(?i)Cookie|User-Agent|Referer|Origin|Accept|Accept-Language")) {
                headers.put(name, sent.optString(name));
            }
        }
    }

    static final class Refusal extends IOException {
        final int status;

        Refusal(int status) {
            super("status " + status);
            this.status = status;
        }
    }

    /** Follows the redirections itself: the cookies only go to the site they are for, and never in clear when they were not. */
    HttpURLConnection open(String address, long from, long length) throws IOException {
        URL url = new URL(address);

        for (int hops = 0; hops < 10; hops++) {
            if (!url.getProtocol().matches("https?")) {
                throw new IOException("not a web address");
            }
            HttpURLConnection connection = route.open(url);
            connection.setConnectTimeout(20_000);
            connection.setReadTimeout(60_000);
            connection.setInstanceFollowRedirects(false);
            boolean home = url.getHost().equalsIgnoreCase(origin.getHost()) && (url.getProtocol().equals("https") || origin.getProtocol().equals("http"));

            for (Map.Entry<String, String> one : headers.entrySet()) {
                if (home || !one.getKey().equalsIgnoreCase("Cookie")) {
                    connection.setRequestProperty(one.getKey(), one.getValue());
                }
            }
            connection.setRequestProperty("Accept-Encoding", "identity"); // positions only mean something uncompressed

            if (from > 0 || length > 0) {
                connection.setRequestProperty("Range", "bytes=" + from + "-" + (length > 0 ? from + length - 1 : ""));
            }
            int status = connection.getResponseCode();

            if (status >= 300 && status < 400 && connection.getHeaderField("Location") != null) {
                url = new URL(url, connection.getHeaderField("Location"));
                connection.disconnect();
                continue;
            }

            if (status != HttpURLConnection.HTTP_OK && status != HttpURLConnection.HTTP_PARTIAL) {
                connection.disconnect();

                throw new Refusal(status);
            }

            return connection;
        }

        throw new IOException("too many redirections");
    }

    /** What to call a file: as its site says, else by the end of its address. */
    static String name(String disposition, String address) {
        String found = null;

        if (disposition != null) {
            Matcher extended = EXTENDED_NAME.matcher(disposition), simple = NAME.matcher(disposition);

            if (extended.find()) {
                found = Uri.decode(extended.group(1).trim());
            } else if (simple.find()) {
                found = simple.group(1) != null ? simple.group(1) : simple.group(2).trim();
            }
        }

        if (found == null && address.startsWith("http")) {
            found = Uri.parse(address).getLastPathSegment();
        }

        return found == null || found.isEmpty() ? "download" : found;
    }

    /** What a site announces, or 0. */
    static long length(String header) {
        return header != null && header.matches("\\d{1,18}") ? Long.parseLong(header) : 0;
    }

    /** The heights a video in pieces can be had in, the best first. Empty when there is no choice. */
    int[] heights() throws IOException {
        HttpURLConnection connection = open(origin.toString(), 0, 0);

        try (InputStream in = connection.getInputStream()) {
            Matcher found = RESOLUTION.matcher(new String(in.readNBytes(1 << 20)));
            TreeSet<Integer> heights = new TreeSet<>();

            while (found.find()) {
                heights.add(Math.min(Integer.parseInt(found.group(1)), Integer.parseInt(found.group(2)))); // a video filmed upright
            }

            return heights.descendingSet().stream().mapToInt(Integer::intValue).toArray();
        } finally {
            connection.disconnect();
        }
    }

    /** The same for the library that puts the pieces of a video together. */
    static final class Source extends BaseDataSource {
        private final Web web;
        private HttpURLConnection connection;
        private InputStream in;
        private Uri uri;
        private long left;
        private boolean opened;

        Source(Web web) {
            super(true);
            this.web = web;
        }

        @Override
        public long open(DataSpec spec) throws IOException {
            uri = spec.uri;
            transferInitializing(spec);

            try {
                connection = web.open(uri.toString(), spec.position, spec.length == C.LENGTH_UNSET ? 0 : spec.length);
            } catch (Refusal e) {
                throw new HttpDataSource.InvalidResponseCodeException(e.status, null, null, Map.of(), spec, new byte[0]);
            }
            in = connection.getInputStream();
            boolean partial = connection.getResponseCode() == HttpURLConnection.HTTP_PARTIAL;

            if (!partial && spec.position > 0) { // the site sent all of it
                in.skipNBytes(spec.position);
            }
            long told = connection.getContentLengthLong();
            left = spec.length != C.LENGTH_UNSET ? spec.length : told < 0 ? C.LENGTH_UNSET : partial ? told : told - spec.position;

            if (left != C.LENGTH_UNSET && left < 0) {
                throw new DataSourceException(PlaybackException.ERROR_CODE_IO_READ_POSITION_OUT_OF_RANGE);
            }
            opened = true;
            transferStarted(spec);

            return left;
        }

        @Override
        public int read(byte[] buffer, int offset, int length) throws IOException {
            if (length == 0) {
                return 0;
            }

            if (left == 0) {
                return C.RESULT_END_OF_INPUT;
            }
            int count = in.read(buffer, offset, left == C.LENGTH_UNSET ? length : (int) Math.min(length, left));

            if (count < 0) {
                if (left != C.LENGTH_UNSET) {
                    throw new IOException("cut short");
                }

                return C.RESULT_END_OF_INPUT;
            }

            if (left != C.LENGTH_UNSET) {
                left -= count;
            }
            bytesTransferred(count);

            return count;
        }

        @Override
        public Uri getUri() {
            return uri;
        }

        @Override
        public void close() throws IOException {
            uri = null;

            if (in != null) {
                in.close();
            }

            if (connection != null) {
                connection.disconnect();
            }
            in = null;
            connection = null;

            if (opened) {
                opened = false;
                transferEnded();
            }
        }
    }

    /** What to save on this phone. */
    record Order(String url, JSONObject headers, String name, boolean stream, boolean sound, int height, Exits.Route route) {
    }
}
