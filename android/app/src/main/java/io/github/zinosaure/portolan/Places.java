package io.github.zinosaure.portolan;

import android.app.Activity;
import android.content.Intent;
import android.widget.Toast;

/** The parts of the app, to go from any of them to any other. Each is found as it was left. */
enum Places {
    HOME(R.drawable.home, R.string.home, HomeActivity.class),
    INTERNET(R.drawable.globe, R.string.web, MainActivity.class),
    FILES(R.drawable.folder, R.string.files_short, FilesActivity.class),
    MEDIA(R.drawable.play, R.string.media, MediaActivity.class),
    TRANSFERS(R.drawable.transfers, R.string.downloads_short, DownloadsActivity.class),
    TERMINAL(R.drawable.terminal, R.string.terminal, TerminalActivity.class),
    APPS(R.drawable.pc, R.string.apps, AppsActivity.class);

    final int icon, label;
    private final Class<? extends Activity> screen;

    Places(int icon, int label, Class<? extends Activity> screen) {
        this.icon = icon;
        this.label = label;
        this.screen = screen;
    }

    void go(Activity from) {
        if ((this == TERMINAL || this == APPS) && !new Server(from).paired()) {
            Toast.makeText(from, R.string.not_paired, Toast.LENGTH_LONG).show();

            return;
        }
        Intent there = new Intent(from, screen).addFlags(Intent.FLAG_ACTIVITY_REORDER_TO_FRONT);

        if (from instanceof RemoteActivity) { // a task by itself, which would show again on leaving the app: the launcher goes in between
            there.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK | Intent.FLAG_ACTIVITY_TASK_ON_HOME);
        }
        from.startActivity(there);
        from.overridePendingTransition(0, 0);
    }

    /**
     * Whether what began a task was beside the app: an application, or what another app shares. Android calls these documents, and tells every
     * service when one of them goes, as it does for the app itself.
     */
    static boolean beside(Intent root) {
        return root != null && (root.getFlags() & Intent.FLAG_ACTIVITY_NEW_DOCUMENT) != 0;
    }

    /** All of them but the one on screen. */
    static void tiles(Sheet sheet, Activity from, Places here) {
        for (Places one : values()) {
            if (one != here) {
                sheet.tile(one.icon, one.label, () -> one.go(from));
            }
        }
    }
}
