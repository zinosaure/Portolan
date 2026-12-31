package io.github.zinosaure.portolan;

import android.app.Activity;
import android.content.Context;
import android.net.nsd.NsdManager;
import android.net.nsd.NsdServiceInfo;
import android.os.Handler;
import android.os.Looper;
import android.util.Log;
import android.widget.LinearLayout;

import java.nio.charset.StandardCharsets;
import java.util.ArrayDeque;
import java.util.HashSet;
import java.util.Queue;
import java.util.Set;

/** Looks for the televisions of the network while its panel is open, and asks which one. */
final class CastPicker implements NsdManager.DiscoveryListener {
    interface Chosen {
        void on(String device, String host, int port);
    }

    private static final String TAG = "PortolanCastPicker", TYPE = "_googlecast._tcp";

    private final Activity activity;
    private final Chosen chosen;
    private final NsdManager network;
    private final Handler ui = new Handler(Looper.getMainLooper());
    private final Queue<NsdServiceInfo> waiting = new ArrayDeque<>(); // Android asks one at a time
    private final Set<String> seen = new HashSet<>();
    private final Sheet sheet;
    private final LinearLayout list;
    private final Ui.Row state;
    private boolean asking, open = true, searching;

    CastPicker(Activity activity, Chosen chosen) {
        this.activity = activity;
        this.chosen = chosen;
        network = activity.getSystemService(NsdManager.class);
        sheet = new Sheet(activity).head(R.drawable.cast, activity.getString(R.string.cast), activity.getString(R.string.cast_how));
        list = Ui.column(activity);
        state = new Ui.Row(activity).fill(R.drawable.search, activity.getString(R.string.cast_searching), "");
        list.addView(state);
        sheet.add(list, 4);
        sheet.add(Ui.secondary(activity, R.string.cast_address, this::askAddress), 6);
        sheet.setOnDismissListener(dialog -> close());
    }

    void show() {
        try {
            network.discoverServices(TYPE, NsdManager.PROTOCOL_DNS_SD, this);
            searching = true;
        } catch (RuntimeException e) { // no such service on this phone, or too many searches
            Log.w(TAG, "no search", e);
        }
        ui.postDelayed(() -> {
            if (open && seen.isEmpty()) {
                state.fill(R.drawable.info, activity.getString(R.string.cast_none), activity.getString(R.string.cast_none_about));
                state.detail.setSingleLine(false);
            }
        }, 8000);
        sheet.show();
    }

    private void close() {
        open = false;

        if (searching) {
            searching = false;
            network.stopServiceDiscovery(this);
        }
    }

    /** For a network that keeps its devices from seeing each other, or a phone behind a VPN. */
    private void askAddress() {
        sheet.dismiss();
        String last = activity.getSharedPreferences("cast", Context.MODE_PRIVATE).getString("address", "");
        Sheet.ask(activity, R.string.cast_address, activity.getString(R.string.cast_address_about), last, R.string.ok, typed -> {
            String[] parts = typed.trim().split(":");

            if (parts[0].isEmpty()) {
                return;
            }
            activity.getSharedPreferences("cast", Context.MODE_PRIVATE).edit().putString("address", typed.trim()).apply();
            chosen.on(parts[0], parts[0], parts.length > 1 && parts[1].matches("\\d{1,5}") ? Integer.parseInt(parts[1]) : Cast.PORT);
        });
    }

    private void next() {
        NsdServiceInfo one = waiting.poll();

        if (one == null || !open) {
            asking = false;

            return;
        }
        asking = true;
        network.resolveService(one, new NsdManager.ResolveListener() {
            @Override
            public void onResolveFailed(NsdServiceInfo service, int error) {
                Log.i(TAG, "not resolved: " + error);
                ui.post(CastPicker.this::next);
            }

            @Override
            public void onServiceResolved(NsdServiceInfo service) {
                ui.post(() -> {
                    add(service);
                    next();
                });
            }
        });
    }

    private void add(NsdServiceInfo service) {
        if (!open || service.getHost() == null || !seen.add(service.getServiceName())) {
            return;
        }
        String name = attribute(service, "fn"), host = service.getHost().getHostAddress();
        String called = name.isEmpty() ? service.getServiceName() : name;
        state.setVisibility(android.view.View.GONE);
        list.addView(new Ui.Row(activity).fill(R.drawable.cast, called, attribute(service, "md")).tap(() -> {
            sheet.dismiss();
            chosen.on(called, host, service.getPort());
        }));
    }

    private static String attribute(NsdServiceInfo service, String key) {
        byte[] value = service.getAttributes().get(key);

        return value == null ? "" : new String(value, StandardCharsets.UTF_8);
    }

    @Override
    public void onServiceFound(NsdServiceInfo service) {
        ui.post(() -> {
            waiting.add(service);

            if (!asking) {
                next();
            }
        });
    }

    @Override
    public void onServiceLost(NsdServiceInfo service) {
    }

    @Override
    public void onDiscoveryStarted(String type) {
    }

    @Override
    public void onDiscoveryStopped(String type) {
    }

    @Override
    public void onStartDiscoveryFailed(String type, int error) {
        Log.w(TAG, "no search: " + error);
        ui.post(() -> searching = false);
    }

    @Override
    public void onStopDiscoveryFailed(String type, int error) {
    }
}
