package io.github.zinosaure.portolan;

import android.app.Activity;

import java.util.ArrayList;
import java.util.List;

/** The servers this phone is paired with: which one the screens show, and what can be done with each. */
final class Servers {
    static void choose(Activity activity) {
        Sheet sheet = new Sheet(activity).head(R.drawable.pc, activity.getString(R.string.my_servers), "");

        for (Server one : Server.all(activity)) {
            sheet.choice(R.drawable.pc, one.name(), addresses(one), one.current(), () -> show(activity, one));
        }
        sheet.item(R.drawable.plus, R.string.pair_another, () -> Pairing.open(activity, null));
        sheet.show();
    }

    /** Asks which one, when there are several. */
    static void ask(Activity activity, int question, java.util.function.Consumer<Server> chosen, Runnable cancelled) {
        List<Server> all = Server.all(activity);

        if (all.size() < 2) {
            chosen.accept(new Server(activity));

            return;
        }
        Sheet sheet = new Sheet(activity).head(question).whenCancelled(cancelled);

        for (Server one : all) {
            sheet.choice(R.drawable.pc, one.name(), addresses(one), one.current(), () -> chosen.accept(one));
        }
        sheet.show();
    }

    private static void show(Activity activity, Server server) {
        if (!server.current()) {
            server.choose();
            HomeActivity.anew(activity);
        }
    }

    static String addresses(Server server) {
        List<String> all = new ArrayList<>();

        for (String address : new String[]{server.local(), server.global()}) {
            if (!address.isEmpty()) {
                all.add(address.replaceFirst("^https?://", ""));
            }
        }

        return String.join(" · ", all);
    }

    /** From the settings. */
    static void menu(Activity activity, Server server, Runnable changed) {
        Sheet sheet = new Sheet(activity).head(R.drawable.pc, server.name(), addresses(server));

        if (!server.current()) {
            sheet.tile(R.drawable.check, R.string.use_server, () -> show(activity, server));
        }
        sheet.tile(R.drawable.edit, R.string.rename, () -> Sheet.ask(activity, R.string.rename, addresses(server), server.name(), R.string.rename, name -> {
            server.rename(name);
            changed.run();
        }));
        // The form with its addresses: only the code is left to type.
        sheet.tile(R.drawable.refresh, R.string.pair_again, () -> Pairing.open(activity, new android.net.Uri.Builder().scheme(Pairing.SCHEME).authority("pair")
                .appendQueryParameter("local", server.local()).appendQueryParameter("public", server.global()).build()));
        sheet.danger(R.drawable.trash, R.string.forget_pc, () -> Sheet.confirm(activity, activity.getString(R.string.forget_pc),
                activity.getString(R.string.forget_pc_sure, server.name()), R.string.forget_yes, () -> {
                    boolean shown = server.current();
                    server.forget();

                    if (shown) {
                        HomeActivity.anew(activity);
                    } else {
                        changed.run();
                    }
                }));
        sheet.show();
    }
}
