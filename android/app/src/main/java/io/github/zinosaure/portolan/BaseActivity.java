package io.github.zinosaure.portolan;

import android.app.Activity;
import android.content.Intent;
import android.net.VpnService;
import android.os.Bundle;
import android.view.KeyEvent;
import android.view.View;

import java.util.function.Consumer;

/** Wears the chosen look, and changes when it does. */
abstract class BaseActivity extends Activity {
    private static final int VPN = 90;

    private Look worn;
    private Switcher switcher;
    private Runnable allowed, denied;

    @Override
    protected void onCreate(Bundle state) {
        worn = Look.apply(this);
        super.onCreate(state);
        Vpn.get(this); // it follows the network for all the screens
    }

    /** Which part of the app this is, for those that are one: the button to go to the others is then over it. */
    Places part() {
        return null;
    }

    @Override
    protected void onPostCreate(Bundle state) {
        super.onPostCreate(state);

        if (part() != null && !isFinishing()) {
            switcher = Switcher.over(this, part());
        }
    }

    /** The way back closes the list first. */
    @Override
    public boolean dispatchKeyEvent(KeyEvent event) {
        if (event.getKeyCode() == KeyEvent.KEYCODE_BACK && switcher != null && switcher.opened()) {
            return event.getAction() != KeyEvent.ACTION_UP || switcher.close();
        }

        return super.dispatchKeyEvent(event);
    }

    /** Out of the way of a film that has the whole screen. */
    final void hideSwitcher(boolean hidden) {
        if (switcher != null) {
            switcher.setVisibility(hidden ? View.GONE : View.VISIBLE);
        }
    }

    /** Android asks the person, the first time. */
    final void startVpn(Server server, Runnable done, Consumer<String> failed) {
        Intent question = VpnService.prepare(this);
        Runnable start = () -> Vpn.get(this).start(server, done, failed);

        if (question == null) {
            start.run();

            return;
        }
        allowed = start;
        denied = () -> failed.accept(getString(R.string.vpn_denied));
        startActivityForResult(question, VPN);
    }

    @Override
    protected void onActivityResult(int request, int outcome, Intent data) {
        super.onActivityResult(request, outcome, data);

        if (request == VPN && allowed != null) {
            (outcome == RESULT_OK ? allowed : denied).run();
            allowed = denied = null;
        }
    }

    @Override
    protected void onRestart() {
        super.onRestart();

        if (worn != Look.current(this)) {
            recreate();
        }
    }
}
