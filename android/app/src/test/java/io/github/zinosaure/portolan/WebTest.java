package io.github.zinosaure.portolan;

import static org.junit.Assert.assertEquals;
import static org.junit.Assert.assertNull;
import static org.junit.Assert.assertThrows;

import org.json.JSONObject;
import org.junit.After;
import org.junit.Before;
import org.junit.Test;

import java.io.BufferedReader;
import java.io.IOException;
import java.io.InputStreamReader;
import java.net.HttpURLConnection;
import java.net.InetAddress;
import java.net.ServerSocket;
import java.net.Socket;
import java.util.Locale;
import java.util.Map;
import java.util.concurrent.ConcurrentHashMap;

public final class WebTest {
    private final Map<String, String> cookies = new ConcurrentHashMap<>(); // path -> what came with it
    private ServerSocket server;
    private int port;

    /** A site in a few lines: one answer for each connection. */
    @Before
    public void start() throws IOException {
        server = new ServerSocket(0, 10, InetAddress.getByName("127.0.0.1"));
        port = server.getLocalPort();
        new Thread(() -> {
            while (!server.isClosed()) {
                try (Socket visitor = server.accept()) {
                    BufferedReader lines = new BufferedReader(new InputStreamReader(visitor.getInputStream()));
                    String path = lines.readLine().split(" ")[1], cookie = "";

                    for (String line; !(line = lines.readLine()).isEmpty(); ) {
                        if (line.toLowerCase(Locale.ROOT).startsWith("cookie: ")) {
                            cookie = line.substring(8);
                        }
                    }
                    cookies.put(path, cookie);
                    String answer = switch (path) {
                        case "/away" -> "302 Found\r\nLocation: http://127.0.0.1:" + port + "/elsewhere"; // another name: another site
                        case "/round" -> "302 Found\r\nLocation: /round";
                        case "/no" -> "403 Forbidden";
                        default -> "200 OK";
                    };
                    visitor.getOutputStream().write(("HTTP/1.1 " + answer + "\r\nContent-Length: 0\r\nConnection: close\r\n\r\n").getBytes());
                } catch (IOException e) {
                    return; // closed
                }
            }
        }).start();
    }

    @After
    public void stop() throws IOException {
        server.close();
    }

    private Web web() throws Exception {
        return new Web("http://localhost:" + port + "/", new JSONObject().put("Cookie", "session=1").put("User-Agent", "me").put("X-Other", "no"), new Exits.Route(null, false));
    }

    @Test
    public void cookiesOnlyGoHome() throws Exception {
        HttpURLConnection connection = web().open("http://localhost:" + port + "/away", 0, 0);
        assertEquals("/elsewhere", connection.getURL().getPath());
        assertEquals("session=1", cookies.get("/away"));
        assertEquals("", cookies.get("/elsewhere"));
        web().open("http://127.0.0.1:" + port + "/piece", 0, 0);
        assertEquals("", cookies.get("/piece"));
    }

    @Test
    public void refusals() {
        assertEquals(403, assertThrows(Web.Refusal.class, () -> web().open("http://localhost:" + port + "/no", 0, 0)).status);
        assertThrows(IOException.class, () -> web().open("http://localhost:" + port + "/round", 0, 0));
        assertThrows(IOException.class, () -> web().open("file:///etc/passwd", 0, 0));
        assertNull(cookies.get("/etc/passwd"));
    }

    @Test
    public void addresses() {
        assertEquals("http://192.0.2.1:8096", Pairing.address(" 192.0.2.1 ", true));
        assertEquals("http://attic.local:9000", Pairing.address("attic.local:9000/", true));
        assertEquals("https://p.example", Pairing.address("p.example", false));
        assertEquals("https://p.example", Pairing.address("https://https://p.example/", false)); // pasted after what was written
        assertEquals("http://p.example", Pairing.address("https://http://p.example", false));
        assertEquals("", Pairing.address("https://", false));
        assertEquals("", Pairing.address("", true));
        assertNull(Pairing.address("ftp://a", true));
        assertNull(Pairing.address("a b", true));
    }
}
