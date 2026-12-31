package io.github.zinosaure.portolan;

import android.content.Context;
import android.content.SharedPreferences;
import android.util.Log;

import org.mozilla.geckoview.AllowOrDeny;
import org.mozilla.geckoview.GeckoResult;
import org.mozilla.geckoview.GeckoRuntime;
import org.mozilla.geckoview.GeckoSession;
import org.mozilla.geckoview.WebExtension;
import org.mozilla.geckoview.WebExtensionController;

import java.util.concurrent.TimeUnit;

/**
 * uBlock Origin, the real extension: installed from Mozilla's catalogue, which signs it, and updated from there. It is
 * not shipped in the app, so its filters and code never depend on a new APK.
 */
final class AdBlocker implements WebExtensionController.PromptDelegate, WebExtension.ActionDelegate, WebExtension.TabDelegate {
    private static final String TAG = "PortolanAdBlocker";
    private static final String ID = "uBlock0@raymondhill.net";
    private static final String SOURCE = "https://addons.mozilla.org/firefox/downloads/latest/ublock-origin/latest.xpi";

    private final Browser browser;
    private final GeckoRuntime runtime;
    private final SharedPreferences saved;
    private WebExtension extension;
    private WebExtension.Action general; // applies to tabs without their own
    private boolean installing;

    AdBlocker(Context context, Browser browser, GeckoRuntime runtime) {
        this.browser = browser;
        this.runtime = runtime;
        saved = context.getSharedPreferences("adblocker", Context.MODE_PRIVATE);
        runtime.getWebExtensionController().setPromptDelegate(this);
        install();
    }

    boolean ready() {
        return extension != null;
    }

    /** Does nothing once installed. Called again when the network was missing the first time. */
    void install() {
        if (installing || extension != null) {
            return;
        }
        installing = true;
        WebExtensionController controller = runtime.getWebExtensionController();
        controller.list().then(all -> {
            for (WebExtension one : all) {
                if (one.id.equals(ID)) {
                    return GeckoResult.fromValue(one);
                }
            }

            return controller.install(SOURCE);
        }).accept(found -> {
            installing = false;
            adopt(found);
            long day = TimeUnit.DAYS.toMillis(1), now = System.currentTimeMillis();

            if (now - saved.getLong("updated", 0) < day) {
                return;
            }
            saved.edit().putLong("updated", now).apply();
            controller.update(found).accept(updated -> {
                if (updated != null) {
                    adopt(updated);
                }
            }, error -> Log.w(TAG, "not updated", error));
        }, error -> {
            installing = false;
            Log.w(TAG, "not installed", error);
        });
    }

    private void adopt(WebExtension found) {
        extension = found;
        extension.setActionDelegate(this);
        extension.setTabDelegate(this);

        for (Tab tab : browser.tabs()) {
            attach(tab);
        }
        Log.i(TAG, "ready, version " + found.metaData.version);
    }

    void attach(Tab tab) {
        if (extension != null) {
            tab.session.getWebExtensionController().setActionDelegate(extension, this);
        }
    }

    /** How many things were blocked on this page, or nothing. */
    static String count(Tab tab) {
        return tab.adBlock == null || tab.adBlock.badgeText == null ? "" : tab.adBlock.badgeText;
    }

    /** Its own panel: what is blocked on this page, and the switch for this site. */
    void open(Tab tab) {
        WebExtension.Action action = tab.adBlock != null ? tab.adBlock : general;

        if (action != null) {
            action.click();
        }
    }

    @Override
    public void onBrowserAction(WebExtension from, GeckoSession session, WebExtension.Action action) {
        if (session == null) {
            general = action;

            return;
        }
        Tab tab = browser.find(session);

        if (tab == null) {
            return;
        }
        tab.adBlock = general == null ? action : action.withDefault(general);
        browser.changed(tab);
    }

    @Override
    public GeckoResult<GeckoSession> onTogglePopup(WebExtension from, WebExtension.Action action) {
        return popup();
    }

    @Override
    public GeckoResult<GeckoSession> onOpenPopup(WebExtension from, WebExtension.Action action) {
        return popup();
    }

    private GeckoResult<GeckoSession> popup() {
        if (browser.ui() == null) {
            return null;
        }
        GeckoSession session = new GeckoSession();
        session.open(runtime);
        browser.ui().showPanel(session);

        return GeckoResult.fromValue(session);
    }

    @Override
    public GeckoResult<GeckoSession> onNewTab(WebExtension from, WebExtension.CreateTabDetails details) {
        return GeckoResult.fromValue(browser.openForGecko(false));
    }

    @Override
    public void onOpenOptionsPage(WebExtension from) {
        browser.open(from.metaData.optionsPageUrl, false);
    }

    @Override
    public GeckoResult<WebExtension.PermissionPromptResponse> onInstallPromptRequest(
            WebExtension asking, String[] permissions, String[] origins, String[] data) {
        boolean ours = asking.id.equals(ID); // a site cannot install anything else

        return GeckoResult.fromValue(new WebExtension.PermissionPromptResponse(ours, ours, false));
    }

    @Override
    public GeckoResult<AllowOrDeny> onUpdatePrompt(WebExtension asking, String[] permissions, String[] origins, String[] data) {
        return asking.id.equals(ID) ? GeckoResult.allow() : GeckoResult.deny();
    }
}
