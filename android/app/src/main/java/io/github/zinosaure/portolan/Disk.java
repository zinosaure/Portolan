package io.github.zinosaure.portolan;

import android.content.Context;
import android.text.format.Formatter;
import android.view.Gravity;
import android.view.View;
import android.widget.LinearLayout;
import android.widget.TextView;

import org.json.JSONArray;
import org.json.JSONObject;

import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;

/** A disk of the server, with the places that are on it. The one nearest to its root stands for it. Kind: "HDD SATA", or nothing when the server cannot tell. */
record Disk(String name, String kind, String model, long used, long total, List<Place> places) {
    record Place(String name, String path, boolean readOnly, long trash) {
    }

    /** What the server says a place is on: see server/drives.go. */
    static String kind(Context context, JSONObject place) {
        JSONObject drive = place.optJSONObject("drive");

        if (drive == null) {
            return "";
        }
        boolean sata = drive.optBoolean("sata");
        int name = switch (drive.optString("kind")) {
            case "nvme" -> R.string.drive_nvme;
            case "ssd" -> sata ? R.string.drive_ssd_sata : R.string.drive_ssd;
            case "hdd" -> sata ? R.string.drive_hdd_sata : R.string.drive_hdd;
            case "usb" -> R.string.drive_usb;
            case "card" -> R.string.drive_card;
            case "network" -> R.string.drive_network;
            case "virtual" -> R.string.drive_virtual;
            default -> 0;
        };

        if (name == 0) {
            return "";
        }

        return drive.has("count") ? context.getString(R.string.drives, drive.optInt("count"), context.getString(name)) : context.getString(name);
    }

    /** From the answers "places" or "storage". Several places can share a disk. */
    static List<Disk> of(Context context, JSONArray found) {
        Map<String, List<JSONObject>> byDisk = new LinkedHashMap<>();

        for (int i = 0; i < found.length(); i++) {
            JSONObject p = found.optJSONObject(i);

            if (p.optLong("total") > 0) {
                byDisk.computeIfAbsent(p.optString("disk") + "/" + p.optLong("total"), disk -> new ArrayList<>()).add(p);
            }
        }
        List<Disk> disks = new ArrayList<>();

        for (List<JSONObject> some : byDisk.values()) {
            JSONObject main = some.get(0);
            List<Place> places = new ArrayList<>();

            for (JSONObject p : some) {
                places.add(new Place(p.optString("name"), p.optString("path"), p.optBoolean("readOnly"), p.optLong("trash")));

                if (length(p) < length(main)) {
                    main = p;
                }
            }
            JSONObject drive = main.optJSONObject("drive");
            disks.add(new Disk(main.optString("name"), kind(context, main), drive == null ? "" : drive.optString("model"), main.optLong("used"), main.optLong("total"), places));
        }

        return disks;
    }

    private static int length(JSONObject place) {
        return place.optString("path").isEmpty() ? Integer.MAX_VALUE : place.optString("path").length();
    }

    static int percent(long used, long total) {
        return (int) Math.round(100.0 * used / Math.max(1, total));
    }

    static boolean nearlyFull(long used, long total) {
        return percent(used, total) >= 90;
    }

    static String amount(Context context, long used, long total) {
        return context.getString(R.string.used_of, Formatter.formatShortFileSize(context, used), Formatter.formatShortFileSize(context, total));
    }

    /** The line of a disk: "HDD SATA · 93 %" under its name, or "93 % used", and a small gauge at the end. */
    static void fill(Ui.Row row, String name, String kind, long used, long total) {
        fill(row, name, kind, used, total, 104);
    }

    static void fill(Ui.Row row, String name, String kind, long used, long total, int gauge) {
        Context context = row.getContext();
        int percent = percent(used, total);
        row.fill(R.drawable.disk, name, kind.isEmpty() ? context.getString(R.string.percent_used, percent) : kind + " · " + context.getString(R.string.percent, percent));
        row.detail.setTextColor(Look.color(context, nearlyFull(used, total) ? R.attr.look_warn : R.attr.look_accent));
        LinearLayout end = Ui.column(context);
        end.setPadding(0, 0, Ui.dp(context, 12), 0);
        TextView amount = Ui.text(context, amount(context, used, total), 12.5f, R.attr.look_text, 500);
        amount.setGravity(Gravity.END);
        LinearLayout.LayoutParams above = new LinearLayout.LayoutParams(-2, -2); // it may be wider than the gauge
        above.gravity = Gravity.END;
        end.addView(amount, above);
        LinearLayout.LayoutParams bar = new LinearLayout.LayoutParams(Ui.dp(context, gauge), Ui.dp(context, 10));
        bar.topMargin = Ui.dp(context, 6);
        bar.gravity = Gravity.END;
        end.addView(new Gauge(context, (double) used / total, nearlyFull(used, total)), bar);
        row.end(end);
    }

    /** The same with room: "93 % utilisés", then a wide gauge. */
    View large(Context context) {
        LinearLayout all = Ui.column(context);
        LinearLayout line = new LinearLayout(context);
        line.addView(Ui.title(context, context.getString(R.string.percent, percent(used, total)), 28));
        TextView word = Ui.text(context, context.getString(R.string.used), 14.5f, R.attr.look_text, 500);
        word.setPadding(Ui.dp(context, 6), 0, 0, 0);
        line.addView(word, new LinearLayout.LayoutParams(0, -2, 1));
        line.addView(Ui.text(context, amount(context, used, total), 14.5f, R.attr.look_text, 500));
        all.addView(line); // aligned on their baseline, whatever their size
        LinearLayout.LayoutParams bar = new LinearLayout.LayoutParams(-1, Ui.dp(context, 20));
        bar.topMargin = Ui.dp(context, 8);
        all.addView(new Gauge(context, (double) used / total, nearlyFull(used, total)), bar);

        return all;
    }
}
