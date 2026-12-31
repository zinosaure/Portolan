package io.github.zinosaure.portolan;

import android.content.Context;
import android.content.SharedPreferences;
import android.os.Handler;
import android.os.Looper;
import android.util.Base64;
import android.util.Log;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

import java.io.IOException;
import java.io.InputStream;
import java.net.HttpURLConnection;
import java.net.URL;
import java.nio.ByteBuffer;
import java.nio.charset.StandardCharsets;
import java.security.GeneralSecurityException;
import java.security.SecureRandom;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.UUID;
import java.util.concurrent.ConcurrentHashMap;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.function.Consumer;
import java.util.stream.Collectors;
import java.util.stream.Stream;

import javax.crypto.Cipher;
import javax.crypto.spec.GCMParameterSpec;
import javax.crypto.spec.SecretKeySpec;

/**
 * One of the servers this phone is paired with, or none yet. Every exchange is encrypted with the key this phone has there; the
 * format is described in server/api.go. One of them is the current one, that the screens show; what goes on in the background
 * keeps its own.
 */
final class Server {
    private static final String TAG = "PortolanServer";
    private static final int NONCE = 12;

    private static final ExecutorService network = Executors.newCachedThreadPool();
    private static final Handler ui = new Handler(Looper.getMainLooper());
    private static final SecureRandom random = new SecureRandom();
    private static final Map<String, String> answered = new ConcurrentHashMap<>(); // server -> the address that last did
    private static final Map<String, Long> clocks = new ConcurrentHashMap<>(); // server -> its clock minus this one's, in milliseconds

    private final Context context;
    private final SharedPreferences saved;
    final String id; // the number it gives itself, empty when there is none

    /** The current one. */
    Server(Context context) {
        this(context, list(context).getString("current", ""));
    }

    private Server(Context context, String id) {
        this.context = context.getApplicationContext();
        this.id = id;
        saved = this.context.getSharedPreferences("server-" + id, Context.MODE_PRIVATE);
    }

    static Server of(Context context, String id) {
        return new Server(context, id);
    }

    private static SharedPreferences list(Context context) {
        return context.getSharedPreferences("servers", Context.MODE_PRIVATE);
    }

    /** In the order they were paired. */
    static List<Server> all(Context context) {
        List<Server> all = new ArrayList<>();

        for (String id : list(context).getString("all", "").split(" ")) {
            if (!id.isEmpty()) {
                all.add(new Server(context, id));
            }
        }

        return all;
    }

    private static void write(Context context, List<String> ids, String current) {
        list(context).edit().putString("all", String.join(" ", ids)).putString("current", current).commit();
    }

    /** With what a server answers to a pairing, and the addresses typed for it. It becomes the current one. */
    static Server add(Context context, JSONObject paired, String local, String global) throws JSONException {
        Server server = new Server(context, paired.getString("server"));

        if (server.paired()) {
            server.leave(); // paired anew: the key of before opens nothing any more
        }
        server.saved.edit().putString("id", paired.getString("id")).putString("key", paired.getString("key"))
                .putString("local", local).putString("public", global).commit();
        server.learn(paired);
        List<String> ids = all(context).stream().map(one -> one.id).filter(id -> !id.equals(server.id)).collect(Collectors.toCollection(ArrayList::new));
        ids.add(server.id);
        write(context, ids, server.id);

        return server;
    }

    void choose() {
        list(context).edit().putString("current", id).commit();
    }

    boolean current() {
        return id.equals(list(context).getString("current", ""));
    }

    /** Asks the server to take this phone off its list. It does not matter if it cannot be reached: the key is erased here. */
    private void leave() {
        Identity before = identity();
        network.execute(() -> {
            try {
                exchange(before, "leave", new JSONObject(), null);
            } catch (Refused | IOException | JSONException | GeneralSecurityException e) {
                Log.i(TAG, "left without a word: " + e.getMessage());
            }
        });
    }

    /** This phone's key, and all that was about this server. */
    void forget() {
        leave();
        List<String> ids = all(context).stream().map(one -> one.id).filter(other -> !other.equals(id)).collect(Collectors.toList());
        write(context, ids, !current() ? list(context).getString("current", "") : ids.isEmpty() ? "" : ids.get(0));
        saved.edit().clear().commit();
        new Shortcuts(context).forget(id);
        new History(context).forget(id);
        new Commands(context, id).forget();
        new ShellAccount(context, this).forget();
    }

    boolean paired() {
        return saved.contains("id");
    }

    String name() {
        String chosen = saved.getString("label", "");

        return chosen.isEmpty() ? saved.getString("name", "") : chosen;
    }

    /** What to call it on this phone. Empty for the name it gives itself. */
    void rename(String name) {
        saved.edit().putString("label", name.trim()).apply();
    }

    /** Its address at home, and through a VPN: the only one that will do for SSH. May be empty. */
    String local() {
        return saved.getString("local", "");
    }

    /** Its address from anywhere, through a proxy. May be empty. */
    String global() {
        return saved.getString("public", "");
    }

    /** Whether the last answer came from outside. */
    boolean far() {
        String route = route();

        return !route.isEmpty() && route.equals(global()) && !route.equals(local());
    }

    /** What the server says of itself wins over what was typed: it may have moved. */
    void learn(JSONObject news) {
        SharedPreferences.Editor edit = saved.edit();

        for (String field : new String[]{"name", "local", "public"}) {
            if (!news.optString(field).isEmpty()) {
                edit.putString(field, news.optString(field));
            }
        }
        edit.apply();
    }

    /** Something else to remember about it. */
    void keep(String name, String value) {
        saved.edit().putString("kept-" + name, value).apply();
    }

    String kept(String name) {
        return saved.getString("kept-" + name, "");
    }

    /** Whether its hidden files are shown, on this phone. The server has the last word: see PORTOLAN_HIDDEN. */
    boolean showsHidden() {
        return !kept("hidden").isEmpty();
    }

    private record Identity(String id, byte[] key, List<String> addresses) {
    }

    private Identity identity() {
        List<String> addresses = Stream.of(local(), global()).filter(address -> !address.isEmpty()).distinct().collect(Collectors.toList());

        return new Identity(saved.getString("id", ""), Base64.decode(saved.getString("key", ""), Base64.DEFAULT), addresses);
    }

    Folder folder(String root, String dir) {
        return new Folder(id, root, dir);
    }

    private static final class Refused extends Exception {
        final boolean locked, secret;

        Refused(String message) {
            this(message, false, false);
        }

        Refused(String message, boolean locked, boolean secret) {
            super(message);
            this.locked = locked;
            this.secret = secret;
        }
    }

    /** Why an operation did not happen. Locked: a one-time code would help. Secret: the password of the archive would. */
    record Failure(String message, boolean locked, boolean secret) {
    }

    /** The network changed: the order of the addresses matters again. */
    static void forgetRoutes() {
        answered.clear();
    }

    /** What a connection that lasts needs to open: see AppStream. */
    record Door(String url, String device, byte[] key, long clock) {
    }

    /** Only once the server has answered something: it is then known where it is, and what time it is there. */
    Door door() {
        Identity me = identity();

        return new Door(route().isEmpty() ? me.addresses.get(0) : route(), me.id, me.key, clocks.getOrDefault(id, 0L));
    }

    /** The address that answered last, or nothing. */
    String route() {
        return answered.getOrDefault(id, "");
    }

    /** Answers on the UI thread, with the operation's data or a message to show. */
    <T> void call(String op, JSONObject arguments, Consumer<T> done, Consumer<String> failed) {
        this.<T>attempt(op, arguments, done, failure -> failed.accept(failure.message()));
    }

    <T> void attempt(String op, JSONObject arguments, Consumer<T> done, Consumer<Failure> failed) {
        run(() -> exchange(identity(), op, arguments, null), data -> {
            @SuppressWarnings("unchecked") T typed = (T) data;
            done.accept(typed);
        }, failed);
    }

    /** A piece of a file, with what the server says about it. */
    record Piece(JSONObject about, byte[] bytes) {
    }

    /** The same as call, for a thread of its own. The message of the exception can be shown. */
    @SuppressWarnings("unchecked")
    <T> T callNow(String op, JSONObject arguments) throws IOException {
        return (T) now(op, arguments, null);
    }

    /** For "read" and "segment", whose answer carries bytes. */
    Piece readNow(String op, JSONObject arguments) throws IOException {
        return (Piece) now(op, arguments, null);
    }

    JSONObject writeNow(JSONObject arguments, byte[] piece) throws IOException {
        return (JSONObject) now("write", arguments, piece);
    }

    /** What the server answered with a sentence, as opposed to a network that failed. */
    static final class Refusal extends IOException {
        Refusal(String message) {
            super(message);
        }
    }

    private Object now(String op, JSONObject arguments, byte[] piece) throws IOException {
        try {
            return exchange(identity(), op, arguments, piece);
        } catch (Refused e) {
            throw new Refusal(e.getMessage());
        } catch (JSONException | GeneralSecurityException e) {
            throw new IOException(context.getString(R.string.unreachable), e);
        }
    }

    private interface Work {
        Object run() throws Refused, IOException, JSONException, GeneralSecurityException;
    }

    private void run(Work work, Consumer<Object> done, Consumer<Failure> failed) {
        network.execute(() -> {
            try {
                Object data = work.run();
                ui.post(() -> done.accept(data));
            } catch (Refused e) {
                ui.post(() -> failed.accept(new Failure(e.getMessage(), e.locked, e.secret)));
            } catch (IOException | JSONException | GeneralSecurityException e) {
                Log.w(TAG, "exchange failed", e);
                ui.post(() -> failed.accept(new Failure(context.getString(R.string.unreachable), false, false)));
            }
        });
    }

    /** Asks each address in turn, starting with the last one that answered. */
    private Object exchange(Identity me, String op, JSONObject arguments, byte[] piece)
            throws Refused, IOException, JSONException, GeneralSecurityException {
        List<String> urls = new ArrayList<>(me.addresses);
        String first = route();

        if (urls.remove(first)) {
            urls.add(0, first);
        }
        IOException last = new IOException("no address");
        boolean refused = false;

        for (String url : urls) {
            try {
                Object data = exchange(url, me, op, arguments, piece);
                answered.put(id, url);

                return data;
            } catch (Elsewhere e) {
                Log.i(TAG, url + ": " + e.getMessage());
                refused |= e.refused;
                last = e;
            }
        }

        if (refused) {
            throw new Refused(context.getString(R.string.refused));
        }

        throw last;
    }

    /** Nothing there, or something that is not our server: another network can have the same local address. */
    private static final class Elsewhere extends IOException {
        final boolean refused;

        Elsewhere(String message, boolean refused) {
            super(message);
            this.refused = refused;
        }
    }

    private Object exchange(String url, Identity me, String op, JSONObject arguments, byte[] piece)
            throws Refused, IOException, JSONException, GeneralSecurityException {
        JSONObject json = null;
        byte[] plain = null;
        int size = 0, at = 0;

        for (int tries = 0; tries < 2 && plain == null; tries++) {
            String number = UUID.randomUUID().toString();
            byte[] answer = send(url, me, number, op, arguments, piece);

            try {
                plain = crypt(Cipher.DECRYPT_MODE, me.key, answer, 0, answer, NONCE, "answer|" + number);
            } catch (GeneralSecurityException e) {
                throw new Elsewhere("not our server", false);
            }
            // With bytes: the length of the JSON, the JSON, the bytes. The first byte tells them apart.
            boolean framed = plain.length > 4 && plain[0] == 0;
            size = framed ? ByteBuffer.wrap(plain).getInt() : plain.length;
            at = framed ? 4 : 0;
            json = new JSONObject(new String(plain, at, size, StandardCharsets.UTF_8));

            if (json.has("now")) { // nothing was done: this phone's clock is off, or the server has just started
                clocks.put(id, json.getLong("now") - System.currentTimeMillis());
                plain = null;
            }
        }

        if (plain == null) {
            throw new Elsewhere("clocks", true);
        }

        if (json.has("error")) {
            throw new Refused(json.getString("error"), json.optBoolean("locked"), json.optBoolean("secret"));
        }

        return at > 0 ? new Piece(json.getJSONObject("data"), Arrays.copyOfRange(plain, at + size, plain.length)) : json.opt("data");
    }

    /** One request and its sealed answer. A silence is not tried elsewhere: the order may have arrived. */
    private byte[] send(String url, Identity me, String number, String op, JSONObject arguments, byte[] piece)
            throws IOException, JSONException, GeneralSecurityException {
        byte[] plain = new JSONObject(arguments.toString()).put("op", op).put("lang", Locale.getDefault().getLanguage())
                .toString().getBytes(StandardCharsets.UTF_8);

        if (piece != null) {
            plain = ByteBuffer.allocate(4 + plain.length + piece.length).putInt(plain.length).put(plain).put(piece).array();
        }
        byte[] body = seal(me.key, plain, "request|" + me.id + "|" + number);
        byte[] order = seal(me.key, new JSONObject().put("id", number).put("time", System.currentTimeMillis() + clocks.getOrDefault(id, 0L)).put("size", body.length)
                .toString().getBytes(StandardCharsets.UTF_8), "order|" + me.id);
        HttpURLConnection connection = (HttpURLConnection) new URL(url + "/api").openConnection();

        try {
            connection.setConnectTimeout(5_000);
            connection.setReadTimeout(60_000);
            connection.setInstanceFollowRedirects(false);
            connection.setRequestMethod("POST");
            connection.setDoOutput(true);
            connection.setRequestProperty("X-Device", me.id);
            connection.setRequestProperty("X-Order", Base64.encodeToString(order, Base64.NO_WRAP));
            connection.setRequestProperty("Content-Type", "application/octet-stream");

            try {
                connection.connect();
            } catch (IOException e) {
                throw new Elsewhere(e.toString(), false);
            }
            connection.getOutputStream().write(body);
            int status = connection.getResponseCode();

            if (status == HttpURLConnection.HTTP_UNAUTHORIZED) {
                throw new Elsewhere("refused", true);
            }

            if (status != HttpURLConnection.HTTP_OK) {
                throw new Elsewhere("status " + status, false);
            }

            try (InputStream in = connection.getInputStream()) {
                byte[] answer = in.readAllBytes();

                if (answer.length < NONCE) {
                    throw new Elsewhere("answer too short", false);
                }

                return answer;
            }
        } finally {
            connection.disconnect();
        }
    }

    static byte[] seal(byte[] key, byte[] plain, String context) throws GeneralSecurityException {
        byte[] nonce = new byte[NONCE];
        random.nextBytes(nonce);
        byte[] sealed = crypt(Cipher.ENCRYPT_MODE, key, nonce, 0, plain, 0, context);

        return ByteBuffer.allocate(NONCE + sealed.length).put(nonce).put(sealed).array();
    }

    static byte[] crypt(int mode, byte[] key, byte[] nonce, int nonceAt, byte[] data, int dataAt, String context)
            throws GeneralSecurityException {
        Cipher cipher = Cipher.getInstance("AES/GCM/NoPadding");
        cipher.init(mode, new SecretKeySpec(key, "AES"), new GCMParameterSpec(128, nonce, nonceAt, NONCE));
        cipher.updateAAD(context.getBytes(StandardCharsets.UTF_8));

        return cipher.doFinal(data, dataAt, data.length - dataAt);
    }

    /** Where the last download went, else the server's choice. */
    Folder lastFolder() {
        return folder(saved.getString("root", ""), saved.getString("dir", ""));
    }

    void setLastFolder(Folder folder) {
        saved.edit().putString("root", folder.root()).putString("dir", folder.dir()).apply();
    }

    static List<String> strings(JSONArray array) {
        List<String> all = new ArrayList<>();

        for (int i = 0; i < array.length(); i++) {
            all.add(array.optString(i));
        }

        return all;
    }

    /** A folder on a server: a root it offers, and a path below it. */
    record Folder(String server, String root, String dir) {
        Folder child(String name) {
            return new Folder(server, root, dir.isEmpty() ? name : dir + "/" + name);
        }

        Folder parent() {
            return new Folder(server, root, dir.contains("/") ? dir.substring(0, dir.lastIndexOf('/')) : "");
        }

        JSONObject json() {
            return json(false);
        }

        /** Hidden: with the hidden files. */
        JSONObject json(boolean hidden) {
            try {
                return new JSONObject().put("root", root).put("dir", dir).putOpt("hidden", hidden ? true : null);
            } catch (JSONException e) {
                throw new IllegalStateException(e);
            }
        }

        String name() {
            return dir.substring(dir.lastIndexOf('/') + 1);
        }

        RemoteFile asFile() {
            return new RemoteFile(server, root, dir.isEmpty() ? "" : parent().dir, name(), true, 0, 0, false, false);
        }

        /** Without saying on which server. */
        String place(Context context) {
            if (root.isEmpty()) {
                return context.getString(R.string.default_folder);
            }

            return RemoteFile.called(root) + (dir.isEmpty() ? "" : " / " + dir.replace("/", " / "));
        }

        String label(Context context) {
            String place = place(context);
            Server owner = Server.of(context, server);

            return owner.current() ? place : owner.name() + ": " + place;
        }
    }
}
