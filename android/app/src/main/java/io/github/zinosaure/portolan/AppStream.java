package io.github.zinosaure.portolan;

import android.util.Log;

import org.json.JSONException;
import org.json.JSONObject;

import java.io.BufferedInputStream;
import java.io.DataInputStream;
import java.io.EOFException;
import java.io.IOException;
import java.net.InetSocketAddress;
import java.net.Socket;
import java.net.URI;
import java.nio.ByteBuffer;
import java.nio.charset.StandardCharsets;
import java.security.GeneralSecurityException;
import java.security.SecureRandom;
import java.util.Base64;
import java.util.Locale;
import java.util.UUID;

import javax.crypto.Cipher;
import javax.crypto.Mac;
import javax.crypto.spec.GCMParameterSpec;
import javax.crypto.spec.SecretKeySpec;
import javax.net.ssl.SSLParameters;
import javax.net.ssl.SSLSocket;
import javax.net.ssl.SSLSocketFactory;

/**
 * An application of the server, on its way here, and what the fingers do on its way there: see server/apps.go. A WebSocket, whose messages are sealed one
 * by one with keys of this connection only. Each has a number that is not sent, so that none can be lost, said again or moved without a trace.
 */
final class AppStream {
    // To here
    static final int PICTURE = 1, SIZE = 2, SOUND = 3, SOUND_KIND = 4, TEXT = 5, END = 6;
    // From here
    static final int FINGER = 1, KEY = 2, WORDS = 3, NEW_SIZE = 4, GOT = 5, PASTED = 6, COPY = 7, STILL_HERE = 8;

    private static final String TAG = "PortolanStream";
    private static final int WHOLE = 0x80, BYTES = 2, CLOSE = 8, PING = 9, PONG = 10, MOST = 16 << 20;
    private static final SecureRandom random = new SecureRandom();

    /** Called on a thread of the connection. */
    interface Listener {
        /** The first byte is the kind. */
        void heard(byte[] message);

        /** Why is empty when nothing tells. */
        void ended(String why);
    }

    /** One direction. */
    private static final class Way {
        private final SecretKeySpec key;
        private long next;

        Way(byte[] phone, String id, String direction) throws GeneralSecurityException {
            Mac mac = Mac.getInstance("HmacSHA256");
            mac.init(new SecretKeySpec(phone, "HmacSHA256"));
            key = new SecretKeySpec(mac.doFinal(("portolan stream 1|" + id + "|" + direction).getBytes(StandardCharsets.UTF_8)), "AES");
        }

        byte[] turn(int mode, byte[] data) throws GeneralSecurityException {
            Cipher cipher = Cipher.getInstance("AES/GCM/NoPadding");
            cipher.init(mode, key, new GCMParameterSpec(128, ByteBuffer.allocate(12).putInt(0).putLong(++next).array()));

            return cipher.doFinal(data);
        }
    }

    private final Listener listener;
    private Socket socket;
    private Way down;
    private volatile Way up; // only once the door is open: what is said before is lost, and must not take a number
    private volatile boolean closed;
    int silence = 45_000; // in milliseconds, after which the other side is gone: three times as long as between two signs of life. Shorter in the test

    /** Opens it on a thread of its own, which then listens. */
    AppStream(Server.Door door, String app, int width, int height, double scale, Listener listener) {
        this.listener = listener;
        new Thread(() -> {
            String why = "";

            try {
                DataInputStream in = open(door, app, width, height, scale);

                while (!closed) {
                    byte[] message = read(in);

                    if (message[0] == END) {
                        why = new String(message, 1, message.length - 1, StandardCharsets.UTF_8);
                        break;
                    }
                    listener.heard(message);
                }
            } catch (IOException | GeneralSecurityException | JSONException | RuntimeException e) {
                if (!closed) {
                    Log.i(TAG, "ended: " + e);
                }
            }
            boolean ours = closed;
            close();

            if (!ours) {
                listener.ended(why);
            }
        }, "stream").start();
    }

    private DataInputStream open(Server.Door door, String app, int width, int height, double scale) throws IOException, GeneralSecurityException, JSONException {
        String id = UUID.randomUUID().toString();
        Way from = new Way(door.key(), id, "from the phone");
        down = new Way(door.key(), id, "to the phone");
        byte[] order = Server.seal(door.key(), new JSONObject().put("id", id).put("time", System.currentTimeMillis() + door.clock())
                .put("app", app).put("width", width).put("height", height).put("scale", scale).put("lang", Locale.getDefault().getLanguage())
                .toString().getBytes(StandardCharsets.UTF_8), "stream|" + door.device());
        URI address = URI.create(door.url());
        boolean safe = "https".equals(address.getScheme());
        int port = address.getPort() > 0 ? address.getPort() : safe ? 443 : 80;
        socket = new Socket();
        socket.connect(new InetSocketAddress(address.getHost(), port), 8_000);

        if (safe) {
            SSLSocket sealed = (SSLSocket) ((SSLSocketFactory) SSLSocketFactory.getDefault()).createSocket(socket, address.getHost(), port, true);
            SSLParameters rules = sealed.getSSLParameters();
            rules.setEndpointIdentificationAlgorithm("HTTPS");
            sealed.setSSLParameters(rules);
            socket = sealed;
        }
        socket.setTcpNoDelay(true);
        socket.setSoTimeout(30_000); // the application may have to start
        byte[] number = new byte[16];
        random.nextBytes(number);
        String host = address.getHost() + (address.getPort() > 0 ? ":" + address.getPort() : "");
        socket.getOutputStream().write(("GET " + address.getRawPath() + "/stream HTTP/1.1\r\nHost: " + host + "\r\nUser-Agent: Portolan\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n"
                + "Sec-WebSocket-Version: 13\r\nSec-WebSocket-Key: " + Base64.getEncoder().encodeToString(number) + "\r\nX-Device: " + door.device() + "\r\nX-Order: "
                + Base64.getEncoder().encodeToString(order) + "\r\n\r\n").getBytes(StandardCharsets.US_ASCII));
        DataInputStream in = new DataInputStream(new BufferedInputStream(socket.getInputStream(), 1 << 16));
        String status = line(in);

        for (String header = status; !header.isEmpty(); ) {
            header = line(in);
        }

        if (!status.contains(" 101")) {
            throw new IOException(status);
        }
        socket.setSoTimeout(silence); // a still application has nothing to say, but the server answers the signs of life
        up = from;

        return in;
    }

    private static String line(DataInputStream in) throws IOException {
        StringBuilder line = new StringBuilder();

        for (int c; (c = in.readUnsignedByte()) != '\n'; ) {
            if (line.length() > 8192) {
                throw new IOException("not a WebSocket");
            }

            if (c != '\r') {
                line.append((char) c);
            }
        }

        return line.toString();
    }

    private byte[] read(DataInputStream in) throws IOException, GeneralSecurityException {
        byte[] message = new byte[0];

        while (true) {
            int first = in.readUnsignedByte();
            long size = in.readUnsignedByte();

            if (size == 126) {
                size = in.readUnsignedShort();
            } else if (size == 127) {
                size = in.readLong();
            }

            if (size < 0 || size + message.length > MOST) {
                throw new IOException("too long");
            }
            byte[] part = new byte[(int) size];
            in.readFully(part);

            switch (first & 15) {
                case CLOSE -> throw new EOFException();
                case PING -> write(PONG, part);
                case PONG -> { }
                default -> {
                    message = message.length == 0 ? part : ByteBuffer.allocate(message.length + part.length).put(message).put(part).array();

                    if ((first & WHOLE) != 0) {
                        return down.turn(Cipher.DECRYPT_MODE, message);
                    }
                }
            }
        }
    }

    private void write(int kind, byte[] message) throws IOException {
        byte[] mask = new byte[4];
        random.nextBytes(mask);
        ByteBuffer out = ByteBuffer.allocate(14 + message.length).put((byte) (WHOLE | kind));

        if (message.length < 126) {
            out.put((byte) (0x80 | message.length));
        } else if (message.length < 1 << 16) {
            out.put((byte) (0x80 | 126)).putShort((short) message.length);
        } else {
            out.put((byte) (0x80 | 127)).putLong(message.length);
        }
        out.put(mask);

        for (int i = 0; i < message.length; i++) {
            out.put((byte) (message[i] ^ mask[i & 3]));
        }

        synchronized (this) {
            socket.getOutputStream().write(out.array(), 0, out.position());
        }
    }

    /** From one thread only: the order is part of the seal. */
    void send(int kind, byte[] body) {
        if (closed || up == null) {
            return;
        }

        try {
            write(BYTES, up.turn(Cipher.ENCRYPT_MODE, ByteBuffer.allocate(1 + body.length).put((byte) kind).put(body).array()));

            if (kind == STILL_HERE) { // that one goes to the application, which says nothing back
                write(PING, new byte[0]);
            }
        } catch (IOException | GeneralSecurityException e) {
            Log.i(TAG, "not sent: " + e);
        }
    }

    void close() {
        closed = true;
        Socket open = socket;

        if (open != null) {
            new Thread(() -> { // Android forbids the network on the thread of the screen, even to leave it
                try {
                    open.close();
                } catch (IOException e) {
                    Log.i(TAG, "not closed: " + e);
                }
            }).start();
        }
    }
}
