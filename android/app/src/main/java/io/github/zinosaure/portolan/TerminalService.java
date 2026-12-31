package io.github.zinosaure.portolan;

import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.app.Service;
import android.content.Context;
import android.content.Intent;
import android.content.pm.ServiceInfo;
import android.graphics.drawable.Icon;
import android.os.Build;
import android.os.IBinder;

import java.util.ArrayList;
import java.util.HashMap;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.stream.Collectors;

/** Keeps the terminals open while one looks at something else, and says so. UI thread only. */
public final class TerminalService extends Service {
    private static final String CHANNEL = "terminal", CLOSE = "close";
    private static final int NOTE = 6;
    private static final List<Shell> open = new ArrayList<>(); // of all the servers
    private static final Map<String, Shell> shown = new HashMap<>(); // server -> the tab last looked at

    /** The tabs of this server, in the order they were opened. */
    static List<Shell> all(Server server) {
        return open.stream().filter(shell -> shell.server.id.equals(server.id) && !shell.over()).collect(Collectors.toList());
    }

    /** The tab to show, or null when there is none. */
    static Shell of(Server server) {
        List<Shell> all = all(server);
        Shell last = shown.get(server.id);

        return all.contains(last) ? last : all.isEmpty() ? null : all.get(all.size() - 1);
    }

    static boolean any() {
        return open.stream().anyMatch(shell -> !shell.over());
    }

    static void show(Shell shell) {
        shown.put(shell.server.id, shell);
    }

    static void keep(Context context, Shell shell) {
        List<Integer> taken = all(shell.server).stream().map(one -> one.number).collect(Collectors.toList());

        shell.number = 1;

        while (taken.contains(shell.number)) {
            shell.number++;
        }
        open.add(shell);
        show(shell);
        context.startForegroundService(new Intent(context, TerminalService.class));
    }

    static void left(Context context, Shell shell) {
        shown.remove(shell.server.id, shell);

        if (open.remove(shell)) {
            if (open.isEmpty()) {
                context.stopService(new Intent(context, TerminalService.class));
            } else {
                context.startService(new Intent(context, TerminalService.class));
            }
        }
    }

    @Override
    public void onCreate() {
        super.onCreate();
        NotificationChannel channel = new NotificationChannel(CHANNEL, getString(R.string.terminal), NotificationManager.IMPORTANCE_LOW);
        channel.setShowBadge(false);
        getSystemService(NotificationManager.class).createNotificationChannel(channel);
    }

    @Override
    public int onStartCommand(Intent intent, int flags, int id) {
        Map<String, Long> each = open.stream().collect(Collectors.groupingBy(shell -> shell.user + "@" + shell.server.name(), LinkedHashMap::new, Collectors.counting()));
        String names = each.entrySet().stream().map(one -> one.getKey() + (one.getValue() > 1 ? " (" + one.getValue() + ")" : "")).collect(Collectors.joining(", "));
        Notification note = new Notification.Builder(this, CHANNEL).setSmallIcon(R.drawable.terminal).setContentTitle(getString(R.string.terminal_open)).setContentText(names)
                .setContentIntent(PendingIntent.getActivity(this, 13, new Intent(this, TerminalActivity.class), PendingIntent.FLAG_IMMUTABLE)).setOngoing(true)
                .addAction(new Notification.Action.Builder(Icon.createWithResource(this, R.drawable.close), getString(R.string.close),
                        PendingIntent.getForegroundService(this, 14, new Intent(this, TerminalService.class).setAction(CLOSE), PendingIntent.FLAG_IMMUTABLE)).build()).build();

        if (Build.VERSION.SDK_INT >= 34) {
            startForeground(NOTE, note, ServiceInfo.FOREGROUND_SERVICE_TYPE_SPECIAL_USE);
        } else {
            startForeground(NOTE, note);
        }

        if (open.isEmpty() || intent != null && CLOSE.equals(intent.getAction())) {
            new ArrayList<>(open).forEach(Shell::close);
            open.clear();
            stopSelf();
        }

        return START_NOT_STICKY;
    }

    @Override
    public void onTaskRemoved(Intent root) {
        if (Places.beside(root)) {
            return;
        }
        new ArrayList<>(open).forEach(Shell::close);
        open.clear();
        stopSelf();
    }

    @Override
    public IBinder onBind(Intent intent) {
        return null;
    }
}
