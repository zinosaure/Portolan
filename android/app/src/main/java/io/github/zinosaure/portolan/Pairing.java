package io.github.zinosaure.portolan;

import android.app.Activity;
import android.content.Context;
import android.content.Intent;
import android.net.Uri;
import android.os.Build;
import android.os.Handler;
import android.os.Looper;
import android.provider.Settings;
import android.util.Base64;
import android.util.Log;

import org.json.JSONException;
import org.json.JSONObject;

import java.io.IOException;
import java.io.InputStream;
import java.net.HttpURLConnection;
import java.net.URI;
import java.net.URISyntaxException;
import java.net.URL;
import java.security.GeneralSecurityException;
import java.security.SecureRandom;
import java.util.ArrayList;
import java.util.List;
import java.util.function.Consumer;

import javax.crypto.Cipher;

/** Gets this phone its key: an address of the server, and the six digits it shows. See server/pairing.go. */
final class Pairing {
    static final String SCHEME = "portolan";
    static final int PORT = 8096;
    private static final String TAG = "PortolanPairing";
    private static final int NONCE = 12;

    /** The form, filled in by a scanned code, by a server known already, or not at all. */
    static void open(Activity activity, Uri link) {
        activity.startActivity(new Intent(activity, PairActivity.class).setData(link));
    }

    /** An address as people type it, or nothing when it is none. At home there is no certificate, and the port is ours. */
    static String address(String typed, boolean local) {
        // Pasted after the beginning that was already written, an address has it twice.
        String text = typed.trim().replaceFirst("(?i)^(https?://)+(?=https?://)", "").replaceFirst("/+$", "");

        if (text.isEmpty() || text.matches("(?i)https?:")) {
            return "";
        }

        if (!text.contains("://")) {
            text = (local ? "http://" : "https://") + text;
        }

        try {
            URI uri = new URI(text);

            if (uri.getHost() == null || !uri.getScheme().matches("(?i)https?")) {
                return null;
            }

            return local && uri.getPort() < 0 && uri.getScheme().equalsIgnoreCase("http") ? text + ":" + PORT : text;
        } catch (URISyntaxException e) {
            return null;
        }
    }

    /** Why it did not work, in words for the form. */
    private static final class Problem extends Exception {
        final int message;
        final boolean elsewhere; // another address may do

        Problem(int message, boolean elsewhere) {
            super(String.valueOf(message));
            this.message = message;
            this.elsewhere = elsewhere;
        }
    }

    /** Answers on the UI thread. The addresses are tried in turn: the one at home first. */
    static void start(Context context, String local, String global, String code, Consumer<Server> done, Consumer<String> failed) {
        Handler ui = new Handler(Looper.getMainLooper());
        String name = Settings.Global.getString(context.getContentResolver(), Settings.Global.DEVICE_NAME);
        String known = name == null || name.isEmpty() ? Build.MANUFACTURER + " " + Build.MODEL : name;
        List<String> addresses = new ArrayList<>(List.of(local, global));
        addresses.removeIf(String::isEmpty);
        new Thread(() -> {
            int why = R.string.pair_no_answer;

            for (String address : addresses) {
                try {
                    JSONObject paired = exchange(address, code, known);
                    ui.post(() -> {
                        try {
                            done.accept(Server.add(context, paired, local, global));
                        } catch (JSONException e) {
                            throw new IllegalStateException(e);
                        }
                    });

                    return;
                } catch (Problem e) {
                    Log.i(TAG, address + ": " + context.getString(e.message));

                    if (!e.elsewhere) {
                        why = e.message;
                        break;
                    }

                    if (e.message != R.string.pair_no_answer) {
                        why = e.message;
                    }
                }
            }
            int message = why;
            ui.post(() -> failed.accept(context.getString(message)));
        }).start();
    }

    private static JSONObject exchange(String address, String code, String name) throws Problem {
        SecureRandom random = new SecureRandom();
        byte[] secret = new byte[32], session = new byte[16];
        random.nextBytes(secret);
        random.nextBytes(session);

        try {
            Cpace ours = new Cpace(code, secret, session);
            Answer first = post(address + "/pair", new JSONObject().put("session", base64(ours.session())).put("share", base64(ours.share())).toString().getBytes());

            if (first.status == HttpURLConnection.HTTP_CONFLICT) {
                throw new Problem(R.string.pair_not_on, false);
            }
            JSONObject begun;
            byte[] key;

            try {
                begun = new JSONObject(new String(first.body));
                key = ours.finish(Base64.decode(begun.getString("share"), Base64.DEFAULT));
            } catch (JSONException | IllegalArgumentException | GeneralSecurityException e) {
                throw new Problem(R.string.pair_not_ours, true);
            }
            String id = begun.getString("id");
            Answer second = post(address + "/pair/" + id, Server.seal(key, new JSONObject().put("name", name).toString().getBytes(), "pair|" + id));

            if (second.status != HttpURLConnection.HTTP_OK || second.body.length < NONCE) {
                throw new Problem(R.string.pair_refused, false);
            }

            return new JSONObject(new String(Server.crypt(Cipher.DECRYPT_MODE, key, second.body, 0, second.body, NONCE, "paired|" + id)));
        } catch (JSONException | GeneralSecurityException e) {
            throw new Problem(R.string.pair_not_ours, true);
        }
    }

    private static String base64(byte[] bytes) {
        return Base64.encodeToString(bytes, Base64.NO_WRAP);
    }

    private record Answer(int status, byte[] body) {
    }

    private static Answer post(String url, byte[] body) throws Problem {
        HttpURLConnection connection = null;

        try {
            connection = (HttpURLConnection) new URL(url).openConnection();
            connection.setConnectTimeout(5_000);
            connection.setReadTimeout(20_000);
            connection.setInstanceFollowRedirects(false);
            connection.setRequestMethod("POST");
            connection.setDoOutput(true);
            connection.setRequestProperty("Content-Type", "application/octet-stream");
            connection.getOutputStream().write(body);
            int status = connection.getResponseCode();

            if (status != HttpURLConnection.HTTP_OK) {
                return new Answer(status, new byte[0]);
            }

            try (InputStream in = connection.getInputStream()) {
                return new Answer(status, in.readNBytes(64 << 10));
            }
        } catch (IOException e) {
            Log.i(TAG, url + ": " + e);

            throw new Problem(R.string.pair_no_answer, true);
        } finally {
            if (connection != null) {
                connection.disconnect();
            }
        }
    }
}
