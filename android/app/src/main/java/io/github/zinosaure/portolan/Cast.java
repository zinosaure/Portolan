package io.github.zinosaure.portolan;

import android.util.Log;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

import java.io.ByteArrayOutputStream;
import java.io.Closeable;
import java.io.DataInputStream;
import java.io.IOException;
import java.io.OutputStream;
import java.net.InetSocketAddress;
import java.net.Socket;
import java.nio.ByteBuffer;
import java.nio.charset.StandardCharsets;
import java.security.GeneralSecurityException;
import java.security.SecureRandom;
import java.security.cert.X509Certificate;

import javax.net.ssl.SSLContext;
import javax.net.ssl.TrustManager;
import javax.net.ssl.X509TrustManager;

/**
 * Talks to a Chromecast, or a television that has one inside: small JSON messages in frames, over TLS. It is asked for the player that all of
 * them have, which is then given an address. Its threads are its own; what it hears is told on one of them.
 */
final class Cast implements Closeable {
    static final int PORT = 8009;
    private static final String TAG = "PortolanCast", PLAYER = "CC1AD845", RECEIVER = "receiver-0", US = "sender-0";
    private static final String CONNECTION = "urn:x-cast:com.google.cast.tp.connection", HEARTBEAT = "urn:x-cast:com.google.cast.tp.heartbeat",
            CONTROL = "urn:x-cast:com.google.cast.receiver", MEDIA = "urn:x-cast:com.google.cast.media";
    private static final int MOST = 1 << 20;

    /** What the television says. Seconds, and between 0 and 1 for the volume. */
    interface Listener {
        void status(String state, double at, double length);

        void volume(double level);

        /** For good. Null when it was asked for, or when the film is over. */
        void ended(String why);
    }

    enum Problem {LOST, REFUSED}

    private final String host;
    private final int port;
    private final JSONObject media;
    private final double from;
    private final Listener listener;
    private Socket socket;
    private OutputStream out;
    private String transport = "", session = ""; // of the player, once it is there
    private int asked, playing = -1; // the number of our last request, and of what plays
    private volatile boolean closed;

    Cast(String host, int port, JSONObject media, double from, Listener listener) {
        this.host = host;
        this.port = port;
        this.media = media;
        this.from = from;
        this.listener = listener;
    }

    void start() {
        new Thread(this::run, "cast").start();
    }

    private void run() {
        try {
            open();
            listen();
        } catch (IOException | GeneralSecurityException | JSONException e) {
            Log.i(TAG, "over: " + e);
            over(Problem.LOST.name());
        }
    }

    /** These devices sign their certificate themselves. Nothing secret is told to them: an address that only serves one film, for a while. */
    private void open() throws IOException, GeneralSecurityException, JSONException {
        SSLContext context = SSLContext.getInstance("TLS");
        context.init(null, new TrustManager[]{new X509TrustManager() {
            @Override
            public void checkClientTrusted(X509Certificate[] chain, String type) {
            }

            @Override
            public void checkServerTrusted(X509Certificate[] chain, String type) {
            }

            @Override
            public X509Certificate[] getAcceptedIssuers() {
                return new X509Certificate[0];
            }
        }}, new SecureRandom());
        Socket plain = new Socket();
        plain.connect(new InetSocketAddress(host, port), 6000);
        socket = context.getSocketFactory().createSocket(plain, host, port, true);
        socket.setSoTimeout(5000);
        out = socket.getOutputStream();
        send(RECEIVER, CONNECTION, new JSONObject().put("type", "CONNECT"));
        ask(RECEIVER, CONTROL, new JSONObject().put("type", "LAUNCH").put("appId", PLAYER));
    }

    private void listen() throws IOException, JSONException {
        DataInputStream in = new DataInputStream(socket.getInputStream());
        int silent = 0;

        while (!closed) {
            int length;

            try {
                length = in.readInt();
            } catch (java.net.SocketTimeoutException e) { // nothing for five seconds: is it still there?
                if (++silent > 4) {
                    throw new IOException("silent", e);
                }
                send(RECEIVER, HEARTBEAT, new JSONObject().put("type", "PING"));
                continue;
            }
            silent = 0;

            if (length <= 0 || length > MOST) {
                throw new IOException("not a frame");
            }
            byte[] frame = new byte[length];
            in.readFully(frame);
            String[] message = read(frame);
            hear(message[0], message[1], new JSONObject(message[2]));
        }
    }

    private void hear(String who, String about, JSONObject said) throws IOException, JSONException {
        switch (about) {
            case HEARTBEAT -> {
                if (said.optString("type").equals("PING")) {
                    send(who, HEARTBEAT, new JSONObject().put("type", "PONG"));
                }
            }
            case CONTROL -> {
                if (said.optString("type").equals("LAUNCH_ERROR")) {
                    over(Problem.REFUSED.name());
                }
                JSONObject status = said.optJSONObject("status");

                if (status != null) {
                    receiver(status);
                }
            }
            case MEDIA -> media(said);
            case CONNECTION -> {
                if (said.optString("type").equals("CLOSE") && who.equals(transport)) { // someone else sent something
                    over(null);
                }
            }
            default -> {
            }
        }
    }

    private void receiver(JSONObject status) throws IOException, JSONException {
        if (status.has("volume")) {
            listener.volume(status.getJSONObject("volume").optDouble("level", 1));
        }
        JSONArray running = status.optJSONArray("applications");
        JSONObject ours = null;

        for (int i = 0; running != null && i < running.length(); i++) {
            if (running.getJSONObject(i).optString("appId").equals(PLAYER)) {
                ours = running.getJSONObject(i);
            }
        }

        if (ours == null) {
            if (!transport.isEmpty()) { // stopped from the television, or by another phone
                over(null);
            }

            return;
        }

        if (transport.isEmpty()) {
            transport = ours.getString("transportId");
            session = ours.getString("sessionId");
            send(transport, CONNECTION, new JSONObject().put("type", "CONNECT"));
            JSONArray tracks = media.optJSONArray("tracks");
            ask(transport, MEDIA, new JSONObject().put("type", "LOAD").put("sessionId", session).put("media", media).put("autoplay", true).put("currentTime", from)
                    .put("activeTrackIds", tracks == null || tracks.length() == 0 ? new JSONArray() : new JSONArray().put(1)));
        }
    }

    private void media(JSONObject said) throws JSONException {
        switch (said.optString("type")) {
            case "LOAD_FAILED", "LOAD_CANCELLED", "INVALID_REQUEST" -> {
                if (playing < 0) {
                    over(Problem.REFUSED.name());
                }
            }
            case "MEDIA_STATUS" -> {
                JSONArray all = said.optJSONArray("status");

                if (all == null || all.length() == 0) {
                    return;
                }
                JSONObject one = all.getJSONObject(0);
                String state = one.optString("playerState");
                playing = one.optInt("mediaSessionId", playing);

                if (state.equals("IDLE")) {
                    String why = one.optString("idleReason");

                    if (!why.isEmpty()) {
                        over(why.equals("ERROR") ? Problem.REFUSED.name() : null);
                    }

                    return;
                }
                JSONObject what = one.optJSONObject("media");
                listener.status(state, one.optDouble("currentTime", 0), what == null ? 0 : what.optDouble("duration", 0));
            }
            default -> {
            }
        }
    }

    private synchronized void over(String why) {
        if (!closed) {
            close();
            listener.ended(why);
        }
    }

    // What the person asks, from any thread

    void play() {
        order("PLAY", 0);
    }

    void pause() {
        order("PAUSE", 0);
    }

    void seek(double to) {
        order("SEEK", to);
    }

    /** The state and the place, when they were not told for a while. */
    void refresh() {
        order("GET_STATUS", 0);
    }

    private void order(String type, double to) {
        later(() -> {
            if (playing >= 0) {
                JSONObject order = new JSONObject().put("type", type).put("mediaSessionId", playing);
                ask(transport, MEDIA, type.equals("SEEK") ? order.put("currentTime", to) : order);
            }
        });
    }

    void volume(double level) {
        later(() -> ask(RECEIVER, CONTROL, new JSONObject().put("type", "SET_VOLUME").put("volume", new JSONObject().put("level", level))));
    }

    /** The television goes back to what it shows when nobody uses it. */
    void stop() {
        later(() -> {
            if (!session.isEmpty()) {
                ask(RECEIVER, CONTROL, new JSONObject().put("type", "STOP").put("sessionId", session));
            }
            over(null);
        });
    }

    private interface Order {
        void run() throws IOException, JSONException;
    }

    private void later(Order order) {
        new Thread(() -> {
            try {
                order.run();
            } catch (IOException e) {
                Log.i(TAG, "not sent: " + e);
                over(Problem.LOST.name());
            } catch (JSONException e) {
                throw new IllegalStateException(e);
            }
        }).start();
    }

    private void ask(String to, String about, JSONObject what) throws IOException, JSONException {
        send(to, about, what.put("requestId", ++asked));
    }

    private synchronized void send(String to, String about, JSONObject what) throws IOException {
        if (closed || out == null) {
            return;
        }
        byte[] message = write(US, to, about, what.toString());
        out.write(ByteBuffer.allocate(4 + message.length).putInt(message.length).put(message).array());
        out.flush();
    }

    @Override
    public synchronized void close() {
        closed = true;

        try {
            if (socket != null) {
                socket.close();
            }
        } catch (IOException e) {
            Log.i(TAG, "closing: " + e);
        }
    }

    // The frame: a protocol buffer whose only fields are four texts and two numbers that are always 0

    static byte[] write(String from, String to, String about, String text) {
        ByteArrayOutputStream message = new ByteArrayOutputStream();
        message.write(1 << 3); // the version
        message.write(0);
        String[] fields = {from, to, about};

        for (int i = 0; i < fields.length; i++) {
            field(message, 2 + i, fields[i]);
        }
        message.write(5 << 3); // text, not bytes
        message.write(0);
        field(message, 6, text);

        return message.toByteArray();
    }

    private static void field(ByteArrayOutputStream message, int number, String text) {
        byte[] bytes = text.getBytes(StandardCharsets.UTF_8);
        message.write(number << 3 | 2);

        for (int left = bytes.length; ; left >>>= 7) {
            message.write(left > 127 ? left & 127 | 128 : left);

            if (left <= 127) {
                break;
            }
        }
        message.write(bytes, 0, bytes.length);
    }

    /** Who says it, about what, and the text. */
    static String[] read(byte[] message) throws IOException {
        String[] found = {"", "", "{}"};
        ByteBuffer in = ByteBuffer.wrap(message);

        try {
            while (in.hasRemaining()) {
                long tag = number(in);
                int kind = (int) (tag & 7);

                if (kind == 0) {
                    number(in);
                    continue;
                }

                if (kind != 2) {
                    throw new IOException("unknown field");
                }
                long length = number(in);

                if (length < 0 || length > in.remaining()) {
                    throw new IOException("cut short");
                }
                byte[] bytes = new byte[(int) length];
                in.get(bytes);

                switch ((int) (tag >>> 3)) {
                    case 2 -> found[0] = new String(bytes, StandardCharsets.UTF_8);
                    case 4 -> found[1] = new String(bytes, StandardCharsets.UTF_8);
                    case 6 -> found[2] = new String(bytes, StandardCharsets.UTF_8);
                    default -> {
                    }
                }
            }
        } catch (RuntimeException e) { // it ends in the middle of a number
            throw new IOException("bad message", e);
        }

        return found;
    }

    private static long number(ByteBuffer in) {
        long value = 0;

        for (int shift = 0; shift < 64; shift += 7) {
            byte one = in.get();
            value |= (long) (one & 127) << shift;

            if (one >= 0) {
                return value;
            }
        }

        throw new IllegalArgumentException("endless number");
    }
}
