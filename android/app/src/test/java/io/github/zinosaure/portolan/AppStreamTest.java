package io.github.zinosaure.portolan;

import static org.junit.Assert.assertEquals;
import static org.junit.Assert.assertTrue;

import org.json.JSONObject;
import org.junit.After;
import org.junit.Before;
import org.junit.Test;

import java.io.DataInputStream;
import java.io.IOException;
import java.net.InetAddress;
import java.net.ServerSocket;
import java.net.Socket;
import java.nio.ByteBuffer;
import java.nio.charset.StandardCharsets;
import java.util.Base64;
import java.util.Locale;
import java.util.concurrent.BlockingQueue;
import java.util.concurrent.LinkedBlockingQueue;
import java.util.concurrent.TimeUnit;

import javax.crypto.Cipher;
import javax.crypto.Mac;
import javax.crypto.spec.SecretKeySpec;

/** With a server in a few lines, that opens the door when it is told to. See server/socket.go for the real one. */
public final class AppStreamTest {
    private static final byte[] KEY = "a key of thirty-two bytes, no less".substring(0, 32).getBytes(StandardCharsets.US_ASCII);
    private static final int BYTES = 0x82, PING = 0x89, PONG = 0x8a; // of a WebSocket, each whole

    private final BlockingQueue<String> heard = new LinkedBlockingQueue<>();
    private ServerSocket server;
    private Socket phone;
    private DataInputStream in;
    private AppStream stream;
    private String asked = "";
    private JSONObject order;

    @Before
    public void knock() throws Exception {
        server = new ServerSocket(0, 1, InetAddress.getByName("127.0.0.1"));
        server.setSoTimeout(5_000);
        stream = new AppStream(new Server.Door("http://127.0.0.1:" + server.getLocalPort(), "me", KEY, 0), "0/Editor", 1080, 2000, 2, new AppStream.Listener() {
            @Override
            public void heard(byte[] message) {
                heard.add(new String(message, 1, message.length - 1, StandardCharsets.UTF_8));
            }

            @Override
            public void ended(String why) {
                heard.add("the end: " + why);
            }
        });
        phone = server.accept();
        phone.setSoTimeout(5_000);
        in = new DataInputStream(phone.getInputStream());

        while (!asked.endsWith("\r\n\r\n")) {
            asked += (char) in.readUnsignedByte();
        }
        byte[] sealed = Base64.getDecoder().decode(asked.replaceFirst("(?s).*X-Order: (\\S+).*", "$1"));
        order = new JSONObject(new String(Server.crypt(Cipher.DECRYPT_MODE, KEY, sealed, 0, sealed, 12, "stream|me"), StandardCharsets.UTF_8));
    }

    @After
    public void leave() throws IOException {
        stream.close();
        phone.close();
        server.close();
    }

    /** Opens the door, and waits until the phone is in. */
    private void open() throws Exception {
        phone.getOutputStream().write("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\n\r\n".getBytes(StandardCharsets.US_ASCII));
        byte[] message = seal(Cipher.ENCRYPT_MODE, "to the phone", 1, "\u0005come in".getBytes(StandardCharsets.UTF_8));
        phone.getOutputStream().write(ByteBuffer.allocate(2 + message.length).put((byte) BYTES).put((byte) message.length).put(message).array());
        assertEquals("come in", heard.poll(5, TimeUnit.SECONDS));
    }

    /** As the server does it: with a key for each direction, and the number of the message, that nobody says. */
    private byte[] seal(int mode, String direction, long number, byte[] message) throws Exception {
        Mac mac = Mac.getInstance("HmacSHA256");
        mac.init(new SecretKeySpec(KEY, "HmacSHA256"));

        return Server.crypt(mode, mac.doFinal(("portolan stream 1|" + order.getString("id") + "|" + direction).getBytes(StandardCharsets.UTF_8)),
                ByteBuffer.allocate(12).putInt(0).putLong(number).array(), 0, message, 0, "");
    }

    /** What the phone says next, if it is of that kind. */
    private byte[] next(int kind) throws IOException {
        assertEquals(kind, in.readUnsignedByte());
        byte[] mask = new byte[4], message = new byte[in.readUnsignedByte() & 127];
        in.readFully(mask);
        in.readFully(message);

        for (int i = 0; i < message.length; i++) {
            message[i] ^= mask[i & 3];
        }

        return message;
    }

    @Test
    public void whatItAsks() throws Exception {
        assertTrue(asked, asked.startsWith("GET /stream HTTP/1.1\r\n"));
        assertTrue(asked, asked.contains("\r\nUser-Agent: Portolan\r\n")); // some proxies refuse those that have none
        assertEquals("0/Editor", order.getString("app"));
        assertEquals(Locale.getDefault().getLanguage(), order.getString("lang")); // the server says why it does not open
    }

    /** A finger on the screen while the application opens: the server counts the messages, and hangs up when one is missing. */
    @Test
    public void whatIsSaidTooEarlyIsNotCounted() throws Exception {
        stream.send(AppStream.FINGER, new byte[6]);
        open();
        stream.send(AppStream.WORDS, "hello".getBytes(StandardCharsets.UTF_8));
        assertEquals("\u0003hello", new String(seal(Cipher.DECRYPT_MODE, "from the phone", 1, next(BYTES)), StandardCharsets.UTF_8));
    }

    /** A computer that loses its power says nothing: only its silence tells. */
    @Test
    public void silenceIsTheEnd() throws Exception {
        stream.silence = 700;
        open();

        for (int i = 1; i <= 4; i++) { // a still application, for longer than that
            stream.send(AppStream.STILL_HERE, new byte[0]);
            assertEquals(1, seal(Cipher.DECRYPT_MODE, "from the phone", i, next(BYTES)).length);
            assertEquals(0, next(PING).length);
            phone.getOutputStream().write(new byte[]{(byte) PONG, 0});
            Thread.sleep(300);
        }
        assertTrue(heard.isEmpty());
        stream.send(AppStream.STILL_HERE, new byte[0]);
        assertEquals("the end: ", heard.poll(5, TimeUnit.SECONDS));
    }
}
