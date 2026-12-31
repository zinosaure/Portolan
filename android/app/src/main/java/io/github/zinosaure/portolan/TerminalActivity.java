package io.github.zinosaure.portolan;

import android.content.ClipData;
import android.content.ClipboardManager;
import android.content.Context;
import android.content.Intent;
import android.graphics.Insets;
import android.graphics.Typeface;
import android.os.Build;
import android.os.Bundle;
import android.os.SystemClock;
import android.security.keystore.KeyPermanentlyInvalidatedException;
import android.text.InputType;
import android.text.TextUtils;
import android.util.Log;
import android.view.Gravity;
import android.view.KeyEvent;
import android.view.View;
import android.view.WindowInsets;
import android.view.inputmethod.EditorInfo;
import android.widget.EditText;
import android.widget.FrameLayout;
import android.widget.HorizontalScrollView;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;
import android.widget.Toast;

import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.security.GeneralSecurityException;
import java.security.Signature;
import java.util.ArrayList;
import java.util.List;

import javax.crypto.Cipher;

/** The terminal of a server. A password is typed once; after that the lock of the phone opens it, each time a session begins. */
public final class TerminalActivity extends BaseActivity implements Shell.Watcher {
    private static final String TAG = "PortolanTerminal";
    private static final long GRACE = 5 * 60_000;
    private static long left; // when the last terminal went out of sight
    private static int refusals; // in a row: some machines ban whoever insists

    private Server server;
    private ShellAccount account;
    private Shell shell;
    private Ui.Header header;
    private FrameLayout page;
    private TerminalView view;
    private LinearLayout tabs;
    private KeyBar keys;
    private HorizontalScrollView strip; // of the tabs, once there are several
    private String folder = "";
    private byte[] typed; // the password of a first time, kept once it has proved right
    private boolean asking, hidden;

    static void open(Context context, Server server, String folder) {
        context.startActivity(new Intent(context, TerminalActivity.class).putExtra("server", server.id).putExtra("folder", folder));
    }

    @Override
    Places part() {
        return Places.TERMINAL;
    }

    @Override
    protected void onCreate(Bundle state) {
        super.onCreate(state);

        if (Build.VERSION.SDK_INT >= 33) {
            setRecentsScreenshotEnabled(false);
        }
        String id = getIntent().getStringExtra("server");
        server = id == null ? new Server(this) : Server.of(this, id);

        if (!server.paired()) {
            finish();

            return;
        }
        folder = getIntent().getStringExtra("folder") == null ? "" : getIntent().getStringExtra("folder");
        account = new ShellAccount(this, server);
        header = new Ui.Header(this, server.name());
        page = new FrameLayout(this);
        LinearLayout root = Ui.column(this);
        tabs = Ui.line(this);
        tabs.setPadding(Ui.dp(this, 10), 0, Ui.dp(this, 10), Ui.dp(this, 6));
        strip = new HorizontalScrollView(this);
        strip.setHorizontalScrollBarEnabled(false);
        strip.addView(tabs);
        root.addView(header);
        root.addView(strip);
        root.addView(page, new LinearLayout.LayoutParams(-1, 0, 1));
        getWindow().setDecorFitsSystemWindows(false);
        root.setOnApplyWindowInsetsListener((all, insets) -> { // the keyboard takes the place of some lines, it does not cover them
            Insets edges = insets.getInsets(WindowInsets.Type.systemBars() | WindowInsets.Type.displayCutout() | WindowInsets.Type.ime());
            root.setPadding(edges.left, edges.top, edges.right, edges.bottom);

            return WindowInsets.CONSUMED;
        });
        setContentView(root);
        shell = TerminalService.of(server);

        if (shell != null) {
            if (!folder.isEmpty()) { // it is open already: go there in it
                shell.type("cd " + Shell.quoted(folder) + "\r");
            }
            hidden = SystemClock.elapsedRealtime() - left > GRACE;
            showTerminal();
        } else if (account.byKey() || account.remembered()) {
            begin();
        } else {
            showForm("");
        }
    }

    @Override
    protected void onStart() {
        super.onStart();

        if (shell != null && left > 0 && SystemClock.elapsedRealtime() - left > GRACE) {
            hidden = true;
        }

        if (page != null) {
            page.setVisibility(hidden ? View.INVISIBLE : View.VISIBLE);
            strip.setVisibility(hidden ? View.INVISIBLE : strip.getVisibility());
        }

        if (shell != null && view != null) { // another screen, opened from a folder, may have shown it meanwhile
            shell.watch(this);
            view.again();

            if (shell.over()) { // and seen it end
                ended(null, "");
            }
        }
    }

    /** Not before: Android dismisses the prompt of a screen that is not in front yet. */
    @Override
    public void onWindowFocusChanged(boolean focused) {
        super.onWindowFocusChanged(focused);

        if (focused && hidden && !asking) {
            asking = true;
            PhoneLock.ask(this, getString(R.string.terminal), server.name(), null, () -> {
                asking = hidden = false;
                page.setVisibility(View.VISIBLE);
                fillTabs();
            }, this::finish);
        }
    }

    @Override
    protected void onStop() {
        super.onStop();

        if (shell != null && !hidden) {
            left = SystemClock.elapsedRealtime();
        }
    }

    @Override
    protected void onDestroy() {
        super.onDestroy();

        if (shell != null) {
            shell.leave(this);
        }
    }

    // Who one is

    private EditText field(LinearLayout form, int label, String value, String hint, int kind) {
        TextView name = Ui.text(this, getString(label), 14, R.attr.look_text, 600);
        form.addView(name, Ui.wide(this, 14));
        EditText field = Ui.field(this, value, hint);
        field.setInputType(InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS | kind);
        field.setContentDescription(getString(label));
        form.addView(field, Ui.wide(this, 6));

        return field;
    }

    private void showForm(String problem) {
        LinearLayout form = Ui.column(this);
        form.setPadding(Ui.dp(this, 20), Ui.dp(this, 4), Ui.dp(this, 20), Ui.dp(this, 24));
        form.addView(Ui.text(this, getString(R.string.shell_how, server.name()), 15, R.attr.look_muted, 400));
        EditText user = field(form, R.string.shell_user, account.user(), "", InputType.TYPE_TEXT_VARIATION_VISIBLE_PASSWORD);
        EditText password = field(form, R.string.shell_password, "", "", InputType.TYPE_TEXT_VARIATION_PASSWORD);
        password.setImeOptions(EditorInfo.IME_ACTION_GO);

        if (!problem.isEmpty()) {
            TextView said = Ui.text(this, problem, 14.5f, R.attr.look_warn, 600);
            said.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);
            form.addView(said, Ui.wide(this, 14));
        }
        Runnable go = () -> {
            if (user.getText().toString().trim().isEmpty() || password.length() == 0) {
                Toast.makeText(this, R.string.shell_both, Toast.LENGTH_LONG).show();

                return;
            }
            account.user(user.getText().toString().trim());
            account.byKey(false);
            connect(password.getText().toString().getBytes(StandardCharsets.UTF_8), null);
        };
        password.setOnEditorActionListener((view, action, event) -> {
            go.run();

            return true;
        });
        form.addView(Ui.primary(this, R.string.connect, go), Ui.wide(this, 18));
        form.addView(Ui.secondary(this, R.string.shell_with_key, () -> {
            account.user(user.getText().toString().trim());
            showKey(password.getText().toString());
        }), Ui.wide(this, 8));
        form.addView(Ui.secondary(this, R.string.shell_place, this::askPlace), Ui.wide(this, 2));
        form.addView(Ui.text(this, getString(PhoneLock.exists(this) ? R.string.shell_kept : R.string.shell_not_kept), 13.5f, R.attr.look_muted, 400), Ui.wide(this, 14));
        show(form);
        (account.user().isEmpty() ? user : password).requestFocus();
    }

    private void show(LinearLayout form) {
        ScrollView scroll = new ScrollView(this);
        scroll.setFillViewport(true);
        scroll.addView(form);
        page.removeAllViews();
        page.addView(scroll);
        header.actions.removeAllViews();
        header.say("");
        fillTabs();
    }

    private void askPlace() {
        String now = account.host().isEmpty() ? "" : account.host() + ":" + account.port();
        Sheet.ask(this, R.string.shell_place, getString(R.string.shell_place_about), now, R.string.ok, text -> {
            String[] parts = text.trim().split(":");
            account.place(parts[0], parts.length > 1 && parts[1].matches("\\d{1,5}") ? Integer.parseInt(parts[1]) : 22);
        });
    }

    /** The other way in. The line can be put there by hand, or with the password, once. */
    private void showKey(String password) {
        String line;

        try {
            if (!PhoneLock.exists(this)) {
                Sheet.say(this, getString(R.string.shell_with_key), getString(R.string.no_lock));

                return;
            }

            if (!account.hasKey()) {
                account.makeKey();
            }
            line = account.line();
        } catch (GeneralSecurityException | IOException e) {
            Log.w(TAG, "no key", e);
            Sheet.say(this, getString(R.string.shell_with_key), getString(R.string.shell_no_chip));

            return;
        }
        LinearLayout form = Ui.column(this);
        form.setPadding(Ui.dp(this, 20), Ui.dp(this, 4), Ui.dp(this, 20), Ui.dp(this, 24));
        form.addView(Ui.text(this, getString(R.string.shell_key_how), 15, R.attr.look_muted, 400));
        EditText user = field(form, R.string.shell_user, account.user(), "", InputType.TYPE_TEXT_VARIATION_VISIBLE_PASSWORD);
        EditText once = field(form, R.string.shell_password_once, password, "", InputType.TYPE_TEXT_VARIATION_PASSWORD);
        TextView install = Ui.primary(this, R.string.shell_install, () -> { });
        install.setOnClickListener(button -> {
            if (user.getText().toString().trim().isEmpty() || once.length() == 0) {
                Toast.makeText(this, R.string.shell_both, Toast.LENGTH_LONG).show();

                return;
            }
            account.user(user.getText().toString().trim());
            install.setEnabled(false);
            install.setAlpha(0.5f);
            Shell one = new Shell(this, server, account, 80, 24);
            one.watch(this);
            one.install(once.getText().toString().getBytes(StandardCharsets.UTF_8), loose -> {
                account.byKey(true);
                account.forgetPassword();

                if (loose.isEmpty()) {
                    begin();
                } else { // it would be refused, and nothing would say why
                    Sheet.say(this, getString(R.string.shell_loose), getString(R.string.shell_loose_about, loose.replace('\n', ' ')));
                    showForm(getString(R.string.shell_loose));
                    account.byKey(false);
                }
            }, (problem, detail) -> {
                install.setEnabled(true);
                install.setAlpha(1);
                refused(problem);
                Sheet.say(this, getString(R.string.shell_with_key), explain(problem, detail));
            });
        });
        form.addView(install, Ui.wide(this, 18));
        TextView shown = Ui.text(this, line, 13, R.attr.look_text, 400);
        shown.setTypeface(Typeface.MONOSPACE);
        shown.setPadding(Ui.dp(this, 14), Ui.dp(this, 12), Ui.dp(this, 14), Ui.dp(this, 12));
        shown.setBackground(Ui.filled(this, R.attr.look_surface, Ui.dp(this, 14)));
        form.addView(Ui.text(this, getString(R.string.shell_by_hand), 14.5f, R.attr.look_muted, 400), Ui.wide(this, 22));
        form.addView(shown, Ui.wide(this, 8));
        form.addView(Ui.secondary(this, R.string.shell_copy, () -> {
            getSystemService(ClipboardManager.class).setPrimaryClip(ClipData.newPlainText("", line));
            Toast.makeText(this, R.string.copied, Toast.LENGTH_SHORT).show();
        }), Ui.wide(this, 4));
        form.addView(Ui.secondary(this, R.string.shell_key_there, () -> {
            if (user.getText().toString().trim().isEmpty()) {
                Toast.makeText(this, R.string.shell_user, Toast.LENGTH_LONG).show();

                return;
            }
            account.user(user.getText().toString().trim());
            account.byKey(true);
            begin();
        }), Ui.wide(this, 2));
        form.addView(Ui.secondary(this, R.string.shell_with_password, () -> showForm("")), Ui.wide(this, 2));
        show(form);
    }

    // Opening

    /** Behind the lock of the phone, each time. */
    private void begin() {
        waiting(getString(R.string.shell_unlock));

        try {
            if (account.byKey()) {
                Signature signer = account.signer();
                PhoneLock.ask(this, getString(R.string.terminal), account.user() + "@" + server.name(), new android.hardware.biometrics.BiometricPrompt.CryptoObject(signer),
                        () -> connect(null, signer), this::giveUp);
            } else {
                Cipher cipher = account.opener();
                PhoneLock.ask(this, getString(R.string.terminal), account.user() + "@" + server.name(), ShellAccount.locked(cipher), () -> {
                    try {
                        byte[] password = account.open(cipher);
                        connect(password, null);
                        typed = null; // nothing to keep: it is there already
                    } catch (GeneralSecurityException e) {
                        again(e);
                    }
                }, this::giveUp);
            }
        } catch (GeneralSecurityException | IOException | RuntimeException e) {
            again(e);
        }
    }

    /** The lock of the phone was taken off, or replaced: what it kept is lost, as it should be. */
    private void again(Exception e) {
        Log.i(TAG, "to type again: " + e);

        if (account.byKey() && e instanceof KeyPermanentlyInvalidatedException) {
            account.byKey(false);
        }
        account.forgetPassword();
        showForm(getString(R.string.shell_again));
    }

    private void waiting(String what) {
        LinearLayout middle = Ui.column(this);
        middle.setGravity(Gravity.CENTER);
        TextView text = Ui.text(this, what, 16, R.attr.look_muted, 500);
        text.setGravity(Gravity.CENTER);
        middle.addView(text);
        show(middle);
    }

    private void connect(byte[] password, Signature signer) {
        typed = password;
        waiting(getString(R.string.shell_connecting, account.user() + "@" + server.name()));
        shell = new Shell(this, server, account, 80, 24);
        shell.watch(this);
        shell.connect(password, signer, folder);
    }

    @Override
    public void connected() {
        refusals = 0;

        if (typed != null && PhoneLock.exists(this)) {
            try {
                account.remember(typed);
            } catch (GeneralSecurityException | IOException e) { // typed again next time
                Log.w(TAG, "not remembered", e);
            }
        }
        typed = null;
        TerminalService.keep(this, shell);
        showTerminal();
        view.showKeyboard();
    }

    private void refused(Shell.Problem problem) {
        if (problem == Shell.Problem.REFUSED || problem == Shell.Problem.KEY_REFUSED) {
            refusals++;
        }
    }

    private String explain(Shell.Problem problem, String detail) {
        return switch (problem) {
            case REFUSED -> getString(R.string.shell_refused) + (refusals > 1 ? "\n" + getString(R.string.shell_banned) : "");
            case KEY_REFUSED -> getString(R.string.shell_key_refused);
            case UNREACHABLE -> getString(R.string.shell_unreachable, detail);
            case NOT_THIS_MACHINE -> getString(R.string.shell_not_this);
            case KEY_KIND -> getString(R.string.shell_key_kind);
            case OFF -> detail;
            case OTHER -> getString(R.string.shell_other, detail);
        };
    }

    @Override
    public void ended(Shell.Problem problem, String detail) {
        boolean was = shell.connected();
        TerminalService.left(this, shell);

        if (isDestroyed()) {
            return;
        }

        if (problem == null && !was) {
            giveUp();

            return;
        }

        if (was) { // what it last said stays to be read
            view.hideKeyboard();
            keys.clear();
            TextView again = Ui.primary(this, R.string.shell_new, () -> {
                shell = null;

                if (account.byKey() || account.remembered()) {
                    begin();
                } else {
                    showForm("");
                }
            });
            keys.only(again);
            header.say(getString(R.string.shell_ended));
            fillTabs();

            return;
        }
        shell = null;
        refused(problem);

        if (problem == Shell.Problem.REFUSED) {
            account.forgetPassword();
        }

        if (problem == Shell.Problem.KEY_REFUSED) {
            account.byKey(false);
        }
        showForm(explain(problem, detail));

        if (problem == Shell.Problem.UNREACHABLE && Vpn.known(server) && !Vpn.get(this).up()) {
            offerVpn();
        }
    }

    /** Away from home, the VPN of the app is enough. */
    private void offerVpn() {
        Sheet.confirm(this, getString(R.string.shell_by_vpn), getString(R.string.shell_by_vpn_about, server.name()), R.string.use_vpn, () -> {
            waiting(getString(R.string.exit_to_home));
            startVpn(server, () -> {
                if (typed != null) { // a moment ago, for nothing
                    connect(typed, null);
                } else if (account.byKey() || account.remembered()) {
                    begin();
                } else {
                    showForm("");
                }
            }, this::showForm);
        });
    }

    @Override
    public void unknown(String fingerprint, Runnable yes, Runnable no) {
        new Sheet(this).head(R.drawable.lock, getString(R.string.shell_unknown), server.name()).text(getString(R.string.shell_unknown_about, fingerprint))
                .buttons(R.string.shell_trust, yes, R.string.cancel).whenCancelled(no).show();
    }

    // The tabs: each is a session of its own, opened by the lock of the phone like the first

    private void fillTabs() {
        List<Shell> all = new ArrayList<>(TerminalService.all(server));

        if (shell != null && shell.connected() && !all.contains(shell)) {
            all.add(shell); // it has ended, and can still be read
        }
        boolean several = all.size() > 1 || !all.isEmpty() && !all.contains(shell);
        strip.setVisibility(hidden ? View.INVISIBLE : several ? View.VISIBLE : View.GONE);
        tabs.removeAllViews();

        for (Shell one : several ? all : List.<Shell>of()) {
            boolean here = one == shell;
            TextView tab = Ui.text(this, one.label(), 14, here ? R.attr.look_on_accent : R.attr.look_text, 600);
            tab.setSingleLine();
            tab.setEllipsize(TextUtils.TruncateAt.START); // the end of a path says where one is
            tab.setMaxWidth(Ui.dp(this, 190));
            tab.setGravity(Gravity.CENTER);
            tab.setMinHeight(Ui.dp(this, 40));
            tab.setPadding(Ui.dp(this, 14), 0, Ui.dp(this, 14), 0);
            tab.setBackground(Ui.rounded(this, Look.color(this, here ? R.attr.look_accent : R.attr.look_raised), Ui.dp(this, 14)));
            tab.setSelected(here);
            tab.setAccessibilityDelegate(Ui.asButton);
            tab.setOnClickListener(view -> look(one));
            LinearLayout.LayoutParams apart = new LinearLayout.LayoutParams(-2, -2);
            apart.rightMargin = Ui.dp(this, 8);
            tabs.addView(tab, apart);

            if (here) {
                strip.post(() -> strip.smoothScrollTo(Math.max(0, tab.getLeft() - Ui.dp(this, 60)), 0));
            }
        }
    }

    /** What is on screen goes on behind, unless it was not there yet. */
    private void aside() {
        if (shell == null) {
            return;
        }
        shell.leave(this);

        if (!shell.connected()) {
            shell.close();
        }

        if (view != null) {
            view.hideKeyboard();
        }
        shell = null;
        view = null;
    }

    private void look(Shell one) {
        if (one == shell) {
            return;
        }
        aside();
        shell = one;
        TerminalService.show(one);
        showTerminal();
    }

    private void newTab() {
        aside();

        if (account.byKey() || account.remembered()) {
            begin();
        } else {
            showForm("");
        }
    }

    /** Back to the tab of before, or out when there is none. */
    private void giveUp() {
        Shell before = TerminalService.of(server);

        if (before == null) {
            finish();
        } else {
            look(before);
        }
    }

    // The terminal

    private void showTerminal() {
        header.actions.removeAllViews();
        header.action(R.drawable.plus, R.string.shell_tab, this::newTab);
        header.action(R.drawable.paste, R.string.shell_paste, () -> view.paste());
        header.action(R.drawable.more, R.string.menu, this::menu);
        header.say(shell.user);
        view = new TerminalView(this);
        view.setPadding(Ui.dp(this, 6), Ui.dp(this, 4), Ui.dp(this, 6), 0);
        keys = new KeyBar(this);
        LinearLayout all = Ui.column(this);
        all.addView(view, new LinearLayout.LayoutParams(-1, 0, 1));
        all.addView(keys, new LinearLayout.LayoutParams(-1, -2));
        page.removeAllViews();
        page.addView(all);
        fillKeys();
        fillTabs();
        shell.watch(this);
        view.show(shell.screen, shell::type, shell::resize, this::fillKeys);
        view.whenSeveral(this::askLines);
        view.whenKept(text -> CommandActivity.add(this, server, text));
        view.requestFocus();
    }

    /** Several lines at once: seen before they go anywhere. */
    private void askLines(String text) {
        int count = text.split("\n", -1).length;
        TextView shown = Ui.text(this, text.length() > 4000 ? text.substring(0, 4000) + "…" : text, 13, R.attr.look_text, 400);
        shown.setTypeface(Typeface.MONOSPACE);
        shown.setTextIsSelectable(true);
        shown.setPadding(Ui.dp(this, 14), Ui.dp(this, 12), Ui.dp(this, 14), Ui.dp(this, 12));
        shown.setBackground(Ui.filled(this, R.attr.look_bg, Ui.dp(this, 14)));
        boolean holds = view.holdsLines();
        Sheet sheet = new Sheet(this).head(R.drawable.paste, getResources().getQuantityString(R.plurals.shell_lines, count, count),
                getString(holds ? R.string.shell_lines_about : R.string.shell_lines_now)).add(shown, 4);

        if (holds) {
            sheet.buttons(R.string.shell_run_all, () -> view.insertAndRun(text), R.string.shell_only_paste, () -> {
                sheet.dismiss();
                view.insert(text);
            });
        } else {
            sheet.buttons(R.string.shell_run_all, () -> view.insertAndRun(text), R.string.cancel);
        }
        sheet.show();
    }

    /** What the keyboard of a phone does not have. */
    private void fillKeys() {
        if (keys == null || shell == null || shell.over()) {
            return;
        }
        keys.clear();
        keys.fill(view);
    }

    private void menu() {
        Sheet sheet = new Sheet(this).head(R.drawable.terminal, server.name(), shell.user + (shell.title.isEmpty() ? "" : " · " + shell.title));
        List<Commands.Command> commands = new Commands(this, server.id).all();
        sheet.section(R.string.commands);

        for (int i = 0; i < commands.size(); i++) {
            Commands.Command one = commands.get(i);
            int place = i;
            sheet.item(one.run() ? R.drawable.play : R.drawable.paste, one.name(), one.start().equals(one.name()) ? "" : one.start(), () -> use(one))
                    .end(Ui.button(this, R.drawable.edit, R.string.command_edit, button -> {
                        sheet.dismiss();
                        CommandActivity.edit(this, server, place);
                    }));
        }
        sheet.item(R.drawable.plus, R.string.command_new, () -> CommandActivity.add(this, server, ""));
        sheet.section(R.string.shell_this);
        sheet.tile(R.drawable.broom, R.string.shell_clear, () -> view.type("\f"));
        sheet.tile(R.drawable.copy, R.string.shell_copy_all, () -> {
            view.copyAll();
            Toast.makeText(this, R.string.copied, Toast.LENGTH_SHORT).show();
        });
        sheet.tile(R.drawable.close, R.string.shell_close, () -> {
            Shell gone = shell;
            aside();
            gone.close();
            TerminalService.left(this, gone);
            giveUp();
        });
        sheet.section(R.string.shell_account);
        sheet.item(R.drawable.key, getString(R.string.shell_other_account), getString(R.string.shell_as, shell.user), () -> Sheet.confirm(this, getString(R.string.shell_other_account), getString(R.string.shell_forget_about),
                R.string.forget_yes, () -> {
                    aside();
                    TerminalService.all(server).forEach(one -> { // all were opened with that account
                        one.close();
                        TerminalService.left(this, one);
                    });
                    account.forget();
                    showForm("");
                }));
        sheet.show();
    }

    /** One of the kept commands. A shell that runs each line as it comes is told of first, when it was only to be put on the prompt. */
    private void use(Commands.Command one) {
        if (one.run()) {
            view.insertAndRun(one.text());
        } else if (one.text().indexOf('\n') >= 0 && !view.holdsLines()) {
            askLines(one.text());
        } else {
            view.insert(one.text());
        }
    }

    @Override
    public void changed(int added) {
        if (view != null) {
            view.changed(added);
        }
    }

    @Override
    public void title(String title) {
        fillTabs();
    }
}
