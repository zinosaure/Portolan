package io.github.zinosaure.portolan;

import android.content.Context;
import android.os.Handler;
import android.os.Looper;
import android.util.Base64;
import android.util.Log;

import com.jcraft.jsch.Channel;
import com.jcraft.jsch.ChannelExec;
import com.jcraft.jsch.ChannelShell;
import com.jcraft.jsch.HostKey;
import com.jcraft.jsch.HostKeyRepository;
import com.jcraft.jsch.Identity;
import com.jcraft.jsch.JSch;
import com.jcraft.jsch.JSchAlgoNegoFailException;
import com.jcraft.jsch.JSchException;
import com.jcraft.jsch.Session;
import com.jcraft.jsch.UIKeyboardInteractive;
import com.jcraft.jsch.UserInfo;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.nio.charset.StandardCharsets;
import java.security.GeneralSecurityException;
import java.security.MessageDigest;
import java.security.Signature;
import java.util.HashSet;
import java.util.Set;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.Semaphore;
import java.util.concurrent.SynchronousQueue;

/**
 * One terminal on a server, over SSH. It goes straight to the machine, by its local address: Portolan's server only says which keys that
 * machine has. The screen is written on the UI thread, where it is drawn.
 */
final class Shell {
    private static final String TAG = "PortolanShell";
    private static final int PIECE = 1 << 15, AHEAD = 8; // pieces read before the screen has taken them

    enum Problem {REFUSED, UNREACHABLE, NOT_THIS_MACHINE, OFF, KEY_REFUSED, KEY_KIND, OTHER}

    /** On the UI thread. */
    interface Watcher {
        /** So many lines went up. */
        void changed(int added);

        void connected();

        /** Null when it ended as it should. */
        void ended(Problem problem, String detail);

        /** Nobody can vouch for this machine: is it the right one? */
        void unknown(String fingerprint, Runnable yes, Runnable no);

        void title(String title);
    }

    final Server server;
    final String user;
    final Screen screen;
    String title = "";
    int number; // among the tabs of its server
    private final Context context;
    private final ShellAccount account;
    private final Handler ui = new Handler(Looper.getMainLooper());
    private final ExecutorService writer = Executors.newSingleThreadExecutor();
    private final Semaphore room = new Semaphore(AHEAD);
    private Watcher watcher;
    private Session session;
    private Channel channel;
    private OutputStream out;
    private volatile boolean over;
    private boolean connected;

    Shell(Context context, Server server, ShellAccount account, int columns, int lines) {
        this.context = context.getApplicationContext();
        this.server = server;
        this.account = account;
        user = account.user();
        screen = new Screen(columns, lines, new Screen.Host() {
            @Override
            public void reply(String text) {
                type(text);
            }

            @Override
            public void title(String said) {
                title = said;

                if (watcher != null) {
                    watcher.title(said);
                }
            }

            @Override
            public void bell() {
            }
        });
    }

    void watch(Watcher watcher) {
        this.watcher = watcher;
    }

    /** Unless another screen looks at it already: Android shows the one below before it closes the one above. */
    void leave(Watcher one) {
        if (watcher == one) {
            watcher = null;
        }
    }

    /** What to call its tab: where it is, when the machine says so, as in "me@attic: ~/Films". */
    String label() {
        String place = title.replaceFirst("^[^\\s@:]+@[^\\s:]+:\\s*", "").trim();

        return place.isEmpty() ? context.getString(R.string.shell_number, number) : number + " · " + place;
    }

    boolean over() {
        return over;
    }

    boolean connected() {
        return connected;
    }

    private interface Told {
        void to(Watcher watcher);
    }

    private void tell(Told what) {
        ui.post(() -> {
            if (watcher != null) {
                what.to(watcher);
            }
        });
    }

    /** With a password, or with the signature that the lock of the phone has allowed. Folder: where to begin, as the machine calls it, or empty. */
    void connect(byte[] password, Signature signer, String folder) {
        new Thread(() -> {
            try {
                open(password, signer);
                begin(folder);
                read();
                end(null, "");
            } catch (Refused e) {
                end(e.problem, e.detail);
            } catch (JSchException | IOException | GeneralSecurityException | RuntimeException e) {
                Log.i(TAG, "over: " + e);
                end(over || connected ? null : Problem.OTHER, String.valueOf(e.getMessage()));
            }
        }, "shell").start();
    }

    private static final class Refused extends Exception {
        final Problem problem;
        final String detail;

        Refused(Problem problem, String detail) {
            this.problem = problem;
            this.detail = detail;
        }
    }

    private void open(byte[] password, Signature signer) throws Refused, JSchException, IOException, GeneralSecurityException {
        String host = account.host();
        int port = account.port();
        Set<String> keys = new HashSet<>();

        try {
            JSONObject about = server.callNow("ssh", new JSONObject());
            JSONArray known = about.optJSONArray("keys");

            for (int i = 0; known != null && i < known.length(); i++) {
                keys.add(known.getString(i));
            }

            if (host.isEmpty()) {
                host = about.getString("host");
                port = Integer.parseInt(about.getString("port"));
            } else if (!host.equals(about.getString("host")) || port != Integer.parseInt(about.getString("port"))) {
                keys.clear(); // another machine: it can only speak of its own
            }
        } catch (Server.Refusal e) {
            if (host.isEmpty()) {
                throw new Refused(Problem.OFF, e.getMessage());
            }
        } catch (IOException e) { // it may be down, and this is how one would find out why
            Log.i(TAG, "the server does not say: " + e);

            if (host.isEmpty()) {
                host = local();
            }
        } catch (JSONException e) {
            throw new IOException(e);
        }

        if (host.isEmpty()) {
            throw new Refused(Problem.UNREACHABLE, "");
        }

        try {
            login(host, port, keys, password, signer, "password");
        } catch (Refused e) {
            // Some machines only ask questions, the first of which is the password. Not tried when the password itself was refused:
            // each try counts, for those that ban.
            if (e.problem != Problem.REFUSED || password == null || e.detail.contains("password") || !e.detail.contains("keyboard-interactive")) {
                throw e;
            }
            login(host, port, keys, password, null, "keyboard-interactive");
        }
    }

    private String local() {
        String address = server.local();

        return address.isEmpty() ? "" : String.valueOf(android.net.Uri.parse(address).getHost());
    }

    private void login(String host, int port, Set<String> keys, byte[] password, Signature signer, String way)
            throws Refused, JSchException, IOException, GeneralSecurityException {
        JSch ssh = new JSch();
        Machines machines = new Machines(keys);
        ssh.setHostKeyRepository(machines);

        if (signer != null) {
            ssh.addIdentity(new ChipKey(account.blob(), signer), null);
        }
        session = ssh.getSession(user, host, port);
        session.setConfig("StrictHostKeyChecking", "yes");
        session.setConfig("PreferredAuthentications", signer != null ? "publickey" : way);
        session.setConfig("NumberOfPasswordPrompts", "1");
        session.setConfig("MaxAuthTries", "1"); // the library insists by itself, and some machines ban whoever does
        session.setServerAliveInterval(30_000);
        session.setServerAliveCountMax(4);

        if (password != null) {
            session.setPassword(password);
            session.setUserInfo(new Answers(new String(password, StandardCharsets.UTF_8)));
        }

        try {
            session.connect(10_000);
        } catch (JSchException e) {
            Log.i(TAG, "not connected: " + e);
            session.disconnect();
            String said = String.valueOf(e.getMessage());

            if (machines.refused) {
                throw new Refused(machines.vouched ? Problem.NOT_THIS_MACHINE : null, "");
            }

            if (e instanceof JSchAlgoNegoFailException none && none.getAlgorithmName().equals("server_host_key")) {
                throw new Refused(Problem.KEY_KIND, "");
            }

            if (said.startsWith("Auth ") || said.contains("Too many authentication")) {
                throw new Refused(signer != null ? Problem.KEY_REFUSED : Problem.REFUSED, said);
            }

            if (e.getCause() instanceof IOException || said.contains("timeout") || said.contains("socket")) {
                throw new Refused(Problem.UNREACHABLE, host + ":" + port);
            }

            throw e;
        }
    }

    private void begin(String folder) throws JSchException, IOException {
        if (folder.isEmpty()) {
            ChannelShell plain = (ChannelShell) session.openChannel("shell");
            plain.setPtyType("xterm-256color", screen.width, screen.height, 0, 0);
            channel = plain;
        } else {
            ChannelExec there = (ChannelExec) session.openChannel("exec");
            there.setPtyType("xterm-256color", screen.width, screen.height, 0, 0);
            there.setPty(true);
            there.setCommand("cd " + quoted(folder) + "; exec \"${SHELL:-/bin/sh}\" -l");
            channel = there;
        }
        out = channel.getOutputStream();
        InputStream in = channel.getInputStream();
        channel.connect(10_000);
        input = in;
        ui.post(() -> {
            connected = true;
            resize(); // it may have changed size meanwhile

            if (watcher != null) {
                watcher.connected();
            }
        });
    }

    private InputStream input;

    static String quoted(String text) {
        return "'" + text.replace("'", "'\\''") + "'";
    }

    /** The screen takes what it can: a program that writes without end has to wait for it, not to fill the memory. */
    private void read() throws IOException {
        byte[] buffer = new byte[PIECE];

        for (int n; (n = input.read(buffer)) >= 0; ) {
            byte[] piece = java.util.Arrays.copyOf(buffer, n);
            room.acquireUninterruptibly();
            ui.post(() -> {
                int before = screen.history.size();
                screen.write(piece, 0, piece.length);
                room.release();

                if (watcher != null) {
                    watcher.changed(Math.max(0, screen.history.size() - before));
                }
            });
        }
    }

    void type(String text) {
        if (over) { // its last screen can still be read, and even folded another way
            return;
        }
        writer.execute(() -> {
            try {
                if (out != null && !over) {
                    out.write(text.getBytes(StandardCharsets.UTF_8));
                    out.flush();
                }
            } catch (IOException e) {
                Log.i(TAG, "not typed: " + e);
            }
        });
    }

    /** After the screen has changed. */
    void resize() {
        if (over) {
            return;
        }
        int columns = screen.width, lines = screen.height;
        writer.execute(() -> {
            if (channel instanceof ChannelShell plain) {
                plain.setPtySize(columns, lines, 0, 0);
            } else if (channel instanceof ChannelExec there) {
                there.setPtySize(columns, lines, 0, 0);
            }
        });
    }

    /** Runs one command and says what it printed. Off the UI thread, on a connection that is already there. */
    String run(String command) throws JSchException, IOException {
        ChannelExec one = (ChannelExec) session.openChannel("exec");
        one.setCommand(command);
        InputStream said = one.getInputStream();
        one.connect(10_000);

        try {
            return new String(said.readAllBytes(), StandardCharsets.UTF_8);
        } finally {
            one.disconnect();
        }
    }

    /** Logs in to put the key of this phone among those of the account, then leaves. Says what may keep the machine from using it. */
    void install(byte[] password, java.util.function.Consumer<String> done, java.util.function.BiConsumer<Problem, String> failed) {
        new Thread(() -> {
            try {
                open(password, null);
                String line = quoted(account.line());
                String loose = run("umask 077; mkdir -p ~/.ssh && { grep -qxF " + line + " ~/.ssh/authorized_keys 2>/dev/null || echo " + line
                        // SSH refuses the keys of an account whose folders others may change.
                        + " >> ~/.ssh/authorized_keys; } && find ~ ~/.ssh ~/.ssh/authorized_keys -maxdepth 0 -perm /022 2>/dev/null").trim();
                ui.post(() -> done.accept(loose));
            } catch (Refused e) {
                ui.post(() -> failed.accept(e.problem, e.detail));
            } catch (JSchException | IOException | GeneralSecurityException | RuntimeException e) {
                Log.w(TAG, "key not installed", e);
                ui.post(() -> failed.accept(Problem.OTHER, String.valueOf(e.getMessage())));
            } finally {
                disconnect();
            }
        }).start();
    }

    void close() {
        over = true;
        new Thread(this::disconnect).start();
    }

    private void disconnect() {
        if (session != null) {
            session.disconnect();
        }
    }

    private void end(Problem problem, String detail) {
        disconnect();
        ui.post(() -> {
            over = true;
            writer.shutdown();
            TerminalService.left(context, this); // nobody may be looking at this tab

            if (watcher != null) {
                watcher.ended(problem, detail);
            }
        });
    }

    /** SHA256:… as every SSH program writes it. */
    static String fingerprint(byte[] key) {
        try {
            return "SHA256:" + Base64.encodeToString(MessageDigest.getInstance("SHA-256").digest(key), Base64.NO_WRAP | Base64.NO_PADDING);
        } catch (GeneralSecurityException e) {
            throw new IllegalStateException(e);
        }
    }

    /** Whether it is the right machine: what the server says of it first, then what the person has accepted, then the question. */
    private final class Machines implements HostKeyRepository {
        final Set<String> known;
        final boolean vouched;
        boolean refused;

        Machines(Set<String> known) {
            this.known = known;
            vouched = !known.isEmpty();
        }

        @Override
        public int check(String host, byte[] key) {
            String text = Base64.encodeToString(key, Base64.NO_WRAP);

            if (known.contains(text) || !vouched && account.trusted().contains(text)) {
                return OK;
            }

            if (vouched) { // someone is in between
                refused = true;

                return CHANGED;
            }
            SynchronousQueue<Boolean> answer = new SynchronousQueue<>();
            tell(one -> one.unknown(fingerprint(key), () -> new Thread(() -> put(answer, true)).start(), () -> new Thread(() -> put(answer, false)).start()));

            try {
                if (watcher != null && answer.take()) {
                    account.trust(key);

                    return OK;
                }
            } catch (InterruptedException e) {
                Thread.currentThread().interrupt();
            }
            refused = true;

            return NOT_INCLUDED;
        }

        private void put(SynchronousQueue<Boolean> answer, boolean yes) {
            try {
                answer.put(yes);
            } catch (InterruptedException e) {
                Thread.currentThread().interrupt();
            }
        }

        @Override
        public void add(HostKey key, UserInfo ui) {
        }

        @Override
        public void remove(String host, String type) {
        }

        @Override
        public void remove(String host, String type, byte[] key) {
        }

        @Override
        public String getKnownHostsRepositoryID() {
            return "portolan";
        }

        @Override
        public HostKey[] getHostKey() {
            return new HostKey[0];
        }

        @Override
        public HostKey[] getHostKey(String host, String type) {
            return new HostKey[0];
        }
    }

    /** The same password for the one question it asks. More than one is another thing than a password, which is not answered here. */
    private static final class Answers implements UserInfo, UIKeyboardInteractive {
        private final String password;
        private boolean said; // once only

        Answers(String password) {
            this.password = password;
        }

        @Override
        public String[] promptKeyboardInteractive(String where, String name, String instruction, String[] prompt, boolean[] echo) {
            if (prompt.length == 0) {
                return new String[0];
            }

            if (said || prompt.length > 1) {
                return null;
            }
            said = true;

            return new String[]{password};
        }

        @Override
        public String getPassphrase() {
            return null;
        }

        @Override
        public String getPassword() {
            return password;
        }

        @Override
        public boolean promptPassword(String message) {
            return false; // it had it already
        }

        @Override
        public boolean promptPassphrase(String message) {
            return false;
        }

        @Override
        public boolean promptYesNo(String message) {
            return false;
        }

        @Override
        public void showMessage(String message) {
        }
    }

    /** The key that stays in the chip: it signs once, what the lock of the phone has allowed. */
    private record ChipKey(byte[] blob, Signature signer) implements Identity {
        @Override
        public boolean setPassphrase(byte[] passphrase) {
            return true;
        }

        @Override
        public byte[] getPublicKeyBlob() {
            return blob;
        }

        @Override
        public byte[] getSignature(byte[] data) {
            try {
                signer.update(data);

                return ShellAccount.signature(signer.sign());
            } catch (GeneralSecurityException | IOException e) {
                Log.w(TAG, "not signed", e);

                return null;
            }
        }

        @Override
        public String getAlgName() {
            return "ecdsa-sha2-nistp256";
        }

        @Override
        public String getName() {
            return "portolan";
        }

        @Override
        public boolean isEncrypted() {
            return false;
        }

        @Override
        public void clear() {
        }
    }
}
