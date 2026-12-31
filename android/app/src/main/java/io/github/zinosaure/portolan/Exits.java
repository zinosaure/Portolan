package io.github.zinosaure.portolan;

import android.content.Context;
import android.content.SharedPreferences;
import android.net.Uri;
import android.net.VpnService;
import android.os.Handler;
import android.os.Looper;
import android.os.SystemClock;
import android.util.Base64;
import android.util.Log;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;
import org.mozilla.geckoview.GeckoPreferenceController;
import org.mozilla.geckoview.GeckoPreferenceController.SetGeckoPreference;
import org.mozilla.geckoview.GeckoResult;

import java.io.IOException;
import java.net.Authenticator;
import java.net.HttpURLConnection;
import java.net.InetSocketAddress;
import java.net.PasswordAuthentication;
import java.net.Proxy;
import java.net.URL;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.HashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.concurrent.ConcurrentHashMap;
import java.util.function.Consumer;
import java.util.stream.Collectors;

/**
 * Which way the browser goes out: the network of this phone, the home of the server through WireGuard, or a country through one of the Gluetun
 * of the server, which can have several. One chooses when opening the browser, and nothing loads before that. A way that breaks is closed until another one is
 * chosen: pages never go out by the ordinary one by themselves. UI thread only, except where it says so.
 */
final class Exits implements Vpn.Watcher {
    enum Way { PLAIN, HOME, GLUETUN }

    /** What opens the proxy of a server. Which: the name of its Gluetun. */
    record Pass(String server, String which, String host, int port, String user, String password) {
    }

    /** The way of a file saved on this phone, when it was asked for. It keeps to it, or fails. From any thread. */
    record Route(Proxy proxy, boolean tunnel) {
        HttpURLConnection open(URL url) throws IOException {
            if (tunnel && !Vpn.running()) {
                throw new IOException("the VPN is off");
            }

            return (HttpURLConnection) (proxy == null ? url.openConnection() : url.openConnection(proxy));
        }
    }

    private static final String TAG = "PortolanExits";
    private static final long AGAIN = 30 * 60_000; // without the browser: it asks once more
    private static final String NOWHERE = "127.0.0.1", HERE = "10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16, 127.0.0.0/8";
    /** The names that the lists of the providers use, and Android does not. */
    private static final String ALIASES = "BN brunei darussalam,CD democratic republic of the congo,CG congo,CI cote d'ivoire,CI ivory coast,CZ czech republic,"
            + "GB uk,HK hong kong,KR korea,KR republic of korea,LA lao people's democratic republic,MK macedonia,MM myanmar,MO macao,MO macau,PS palestine,"
            + "RU russian federation,SY syrian arab republic,TR turkey,US usa,VN viet nam";
    private static final int USER = GeckoPreferenceController.PREF_BRANCH_USER;

    private static volatile Pass pass; // of the current way; null unless it is Gluetun
    private static final Map<String, Pass> passes = new ConcurrentHashMap<>(); // the latest for each proxy, for what is still being saved
    private static Map<String, String> codes; // the name of a country in English -> its code

    private final Browser browser;
    private final Context context;
    private final SharedPreferences saved;
    private final Handler ui = new Handler(Looper.getMainLooper());
    private final Runnable look = this::look;
    private Way way; // null until chosen
    private boolean asked; // there was something to choose from, then
    private String which = "", country = ""; // of a Gluetun
    private int turn; // an answer that comes after another choice is for nobody
    private long left;

    Exits(Browser browser) {
        this.browser = browser;
        context = browser.context;
        saved = context.getSharedPreferences("exits", Context.MODE_PRIVATE);
        Vpn.get(context).watch(this);
        Authenticator.setDefault(new Authenticator() { // for what this phone fetches without the engine
            @Override
            protected PasswordAuthentication getPasswordAuthentication() {
                Pass one = getRequestorType() == RequestorType.PROXY ? passes.get(getRequestingHost() + ":" + getRequestingPort()) : null;

                return one == null ? null : new PasswordAuthentication(one.user, one.password.toCharArray());
            }
        });
    }

    // What there is to choose from

    static void learn(Server server, JSONObject news) {
        server.learn(news);
        server.keep("vpn", news.optString("vpn"));
        JSONArray ways = news.optJSONArray("ways");
        // A server from before says that it has one, without a name.
        server.keep("gluetun", ways != null ? String.join("\n", Server.strings(ways)) : news.optBoolean("gluetun") ? "Gluetun" : "");
        server.keep("exits", "known");
    }

    /** The names of those that a server has. */
    static List<String> gluetuns(Server server) {
        String all = server.kept("gluetun");

        return all.isEmpty() ? List.of() : List.of((all.equals("yes") ? "Gluetun" : all).split("\n")); // "yes" is what this app kept when there was only one
    }

    /** Whether there is something to ask. The first time, only the server can tell. */
    void ready(Consumer<Boolean> answer) {
        Server server = new Server(context);
        Runnable say = () -> answer.accept(choice(server));

        if (!server.paired() || !server.kept("exits").isEmpty()) {
            say.run();

            return;
        }
        server.<JSONObject>call("home", new JSONObject(), news -> {
            learn(server, news);
            say.run();
        }, error -> say.run());
    }

    boolean choice() {
        return choice(new Server(context));
    }

    private static boolean choice(Server server) {
        return server.paired() && (Vpn.known(server) || !gluetuns(server).isEmpty());
    }

    // Where it is

    /** Pages may load: a way was chosen during this visit, and there is nothing new to choose from. */
    boolean open() {
        Server server = new Server(context);
        boolean old = left > 0 && SystemClock.elapsedRealtime() - left > AGAIN && WebPlayback.playing() == null;
        boolean more = !asked && server.paired() && (server.kept("exits").isEmpty() || choice(server));

        return way != null && !old && !more;
    }

    /** The browser goes out of sight. */
    void leave() {
        left = SystemClock.elapsedRealtime();
    }

    /** It is the same visit, or the same way again. */
    void stay() {
        left = 0;
        browser.moved(false);
    }

    Way way() {
        return way;
    }

    /** The current one, or that of the last time. */
    Way last() {
        return way != null ? way : Way.valueOf(saved.getString("way", Way.PLAIN.name()));
    }

    /** Whether it is this one now, or was the last time. */
    boolean chosen(Way one, String name) {
        return last() == one && (one != Way.GLUETUN || name.equals(way != null ? which : saved.getString("which", name)));
    }

    /** The countries chosen lately, the latest first. */
    List<String> lately() {
        String all = saved.getString("countries", "");

        return all.isEmpty() ? List.of() : List.of(all.split("\n"));
    }

    String label() {
        return switch (last()) {
            case PLAIN -> context.getString(R.string.exit_plain);
            case HOME -> context.getString(R.string.exit_home);
            case GLUETUN -> !country.isEmpty() ? named(country) : which.isEmpty() ? saved.getString("which", context.getString(R.string.exit_gluetun)) : which;
        };
    }

    /** Says in a request for the server which way the browser goes out, for the download to go the same way. From any thread. */
    static JSONObject mark(JSONObject request) throws JSONException {
        Pass now = pass;

        return request.put("exit", now != null).put("way", now == null ? "" : now.which);
    }

    static Route route() {
        Pass now = pass;
        // Unresolved, or the question of the proxy would come with the name that the network gives this address.
        return new Route(now == null ? null : new Proxy(Proxy.Type.HTTP, InetSocketAddress.createUnresolved(now.host, now.port)), Vpn.running());
    }

    /** What the server calls Switzerland, in the language of this phone. */
    static String named(String country) {
        if (codes == null) {
            codes = new HashMap<>();

            for (String one : ALIASES.split(",")) {
                codes.put(one.substring(3), one.substring(0, 2));
            }

            for (String code : Locale.getISOCountries()) {
                codes.put(new Locale("", code).getDisplayCountry(Locale.ENGLISH).replace("&", "and").toLowerCase(Locale.ROOT), code);
            }
        }
        String code = codes.get(country.replace("&", "and").toLowerCase(Locale.ROOT));

        return code == null ? country : new Locale("", code).getDisplayCountry();
    }

    // Choosing

    /** What was being done is for nobody any more. */
    void forget() {
        turn++;
    }

    /** No way out until the next choice. */
    void close() {
        forget();
        way = null;
        Vpn.get(context).stop(() -> { });
    }

    void plain(Runnable done, Consumer<String> failed) {
        if (way == Way.PLAIN && !Vpn.get(context).up()) {
            asked = choice();
            stay();
            done.run();

            return;
        }
        int mine = ++turn;
        way = null; // what the VPN says as it stops is of no interest
        Vpn.get(context).stop(() -> set(mine, Way.PLAIN, "", "", null, done, failed));
    }

    void home(BaseActivity activity, Runnable done, Consumer<String> failed) {
        int mine = ++turn;
        near(activity, server -> set(mine, Way.HOME, "", "", null, done, failed), failed);
    }

    /** The answer of the server about one of them: the countries, and the one it is in. */
    void countries(BaseActivity activity, String name, Consumer<JSONObject> done, Consumer<String> failed) {
        near(activity, server -> server.call("exits", asking(name), done, failed), failed);
    }

    private static JSONObject asking(String name) {
        try {
            return new JSONObject().put("way", name);
        } catch (JSONException e) {
            throw new IllegalStateException(e);
        }
    }

    /** Empty for the country it is in. After countries(), which made sure of the way there. */
    void gluetun(String name, String wanted, Runnable done, Consumer<String> failed) {
        int mine = ++turn;
        Server server = new Server(context);

        try {
            server.<JSONObject>call("exit", asking(name).put("country", wanted), answer -> {
                Pass given = pass(server, name, answer);

                if (given == null) {
                    failed.accept(context.getString(R.string.exit_local));
                } else {
                    set(mine, Way.GLUETUN, name, answer.optJSONObject("exit").optString("country"), given, done, failed);
                }
            }, failed);
        } catch (JSONException e) {
            throw new IllegalStateException(e);
        }
    }

    /** At the local address of the server: at home, or else through its VPN. */
    private void near(BaseActivity activity, Consumer<Server> done, Consumer<String> failed) {
        Server server = new Server(context);
        Runnable tunnel = () -> {
            if (Vpn.known(server)) {
                activity.startVpn(server, () -> done.accept(server), failed);
            } else {
                failed.accept(context.getString(R.string.exit_far));
            }
        };

        if (Vpn.get(context).up()) {
            tunnel.run();

            return;
        }
        Server.forgetRoutes(); // the local address first
        server.<JSONObject>call("home", new JSONObject(), news -> {
            learn(server, news);

            if (server.far()) {
                tunnel.run();
            } else {
                done.accept(server);
            }
        }, error -> tunnel.run());
    }

    private void set(int mine, Way to, String name, String place, Pass with, Runnable done, Consumer<String> failed) {
        if (mine != turn) {
            return;
        }
        boolean same = way == to && which.equals(name) && country.equals(place);
        pass = with;
        way = null;
        Runnable settled = () -> {
            if (mine != turn) {
                return;
            }
            way = to;
            which = name;
            country = place;
            asked = choice();
            left = 0;
            SharedPreferences.Editor edit = saved.edit().putString("way", to.name()).putString("which", name);

            if (!place.isEmpty()) {
                List<String> all = new ArrayList<>(lately());
                all.remove(place);
                all.add(0, place);
                edit.putString("countries", String.join("\n", all.subList(0, Math.min(3, all.size()))));
            }
            edit.apply();
            browser.moved(!same);
            done.run();
        };
        // The ordinary way is open even if the engine keeps its settings to itself.
        route(with == null ? "" : with.host, with == null ? 0 : with.port, settled, to == Way.PLAIN ? error -> settled.run() : failed);
    }

    /** Where the engine sends all it asks for. Without a host, its own settings are back: the usual way. */
    private void route(String host, int port, Runnable done, Consumer<String> failed) {
        List<SetGeckoPreference<?>> all = List.of(
                SetGeckoPreference.setIntPref("network.proxy.type", 1, USER),
                SetGeckoPreference.setStringPref("network.proxy.http", host, USER),
                SetGeckoPreference.setIntPref("network.proxy.http_port", port, USER),
                SetGeckoPreference.setStringPref("network.proxy.ssl", host, USER),
                SetGeckoPreference.setIntPref("network.proxy.ssl_port", port, USER),
                SetGeckoPreference.setStringPref("network.proxy.no_proxies_on", HERE, USER), // the network one is on, by its numbers
                SetGeckoPreference.setBoolPref("network.proxy.failover_direct", false, USER),
                SetGeckoPreference.setBoolPref("network.proxy.allow_bypass", false, USER),
                // Names are looked up at the other end. The engine would still ask for one here, to know whether the site has HTTPS.
                SetGeckoPreference.setBoolPref("network.dns.disablePrefetch", true, USER),
                SetGeckoPreference.setBoolPref("network.dns.native_https_query", false, USER),
                SetGeckoPreference.setBoolPref("network.dns.upgrade_with_https_rr", false, USER),
                SetGeckoPreference.setBoolPref("network.dns.use_https_rr_as_altsvc", false, USER),
                SetGeckoPreference.setBoolPref("media.peerconnection.ice.proxy_only", true, USER)); // calls tell the address of the phone
        GeckoResult<Boolean> set = host.isEmpty()
                ? GeckoResult.allOf(all.stream().map(one -> GeckoPreferenceController.clearGeckoUserPref(one.pref)).collect(Collectors.toList())).map(cleared -> true)
                : GeckoPreferenceController.setGeckoPrefs(all).map(each -> each != null && !each.containsValue(false));
        set.accept(fine -> {
            if (Boolean.TRUE.equals(fine)) {
                done.run();
            } else {
                failed.accept(context.getString(R.string.exit_failed));
            }
        }, error -> {
            Log.w(TAG, "the engine", error);
            failed.accept(context.getString(R.string.exit_failed));
        });
    }

    // When it breaks

    private void shut() {
        route(NOWHERE, 1, () -> { }, error -> { });
    }

    @Override
    public void vpnStarted() {
        if (way == Way.PLAIN) { // for the terminal: it carries the whole app
            way = Way.HOME;
            browser.moved(false);
        }
    }

    @Override
    public void vpnLost() {
        if (way == null || way == Way.PLAIN) {
            return;
        }
        turn++;
        way = null;
        shut();

        if (browser.ui() != null) {
            browser.ui().askExit(context.getString(R.string.exit_lost));
        }
    }

    /** At home a moment ago, without a tunnel: perhaps not any more. */
    @Override
    public void networkChanged() {
        if (way == null || way == Way.PLAIN || Vpn.get(context).up()) {
            return;
        }
        shut();
        ui.removeCallbacks(look);
        ui.postDelayed(look, 1500); // several come in a row
    }

    private void look() {
        if (way == null || way == Way.PLAIN || Vpn.get(context).up()) {
            return;
        }
        int mine = ++turn;
        Pass now = pass;
        Server server = now == null ? new Server(context) : Server.of(context, now.server);
        Runnable again = () -> {
            if (mine == turn) {
                route(now == null ? "" : now.host, now == null ? 0 : now.port, () -> { }, error -> vpnLost());
            }
        };
        Runnable tunnel = () -> {
            if (mine != turn) {
                return;
            }

            if (Vpn.known(server) && VpnService.prepare(context) == null) {
                Vpn.get(context).start(server, again, error -> vpnLost());
            } else {
                vpnLost();
            }
        };
        server.<JSONObject>call("home", new JSONObject(), news -> (server.far() ? tunnel : again).run(), error -> tunnel.run());
    }

    // The proxy

    private static Pass pass(Server server, String name, JSONObject answer) {
        Uri local = Uri.parse(server.local());
        String[] parts = new String(Base64.decode(answer.optString("pass"), Base64.DEFAULT), StandardCharsets.UTF_8).split(":");

        if (!"http".equals(local.getScheme()) || local.getHost() == null || parts.length != 2) {
            return null;
        }

        Pass given = new Pass(server.id, name, local.getHost(), local.getPort() < 0 ? 80 : local.getPort(), parts[0], parts[1]);
        passes.put(given.host + ":" + given.port, given);

        return given;
    }

    /** What the engine shows the proxy. Refused: that one is too old, or the server was changed. */
    void show(boolean refused, Consumer<Pass> answer) {
        Pass now = pass;

        if (now == null || !refused) {
            answer.accept(now);

            return;
        }

        try {
            Server server = Server.of(context, now.server);
            server.<JSONObject>call("exit", asking(now.which).put("country", ""), given -> {
                Pass fresh = pass(server, now.which, given);

                if (pass == now && fresh != null) {
                    pass = fresh;
                }
                answer.accept(pass == now ? null : pass);
            }, error -> answer.accept(null));
        } catch (JSONException e) {
            throw new IllegalStateException(e);
        }
    }
}
