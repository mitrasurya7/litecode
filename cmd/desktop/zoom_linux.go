//go:build linux && cgo && webkit2_41

package main

/*
#cgo pkg-config: gtk+-3.0 webkit2gtk-4.1
#include <gtk/gtk.h>
#include <gdk/gdkkeysyms.h>
#include <webkit2/webkit2.h>

static GtkWidget* find_webview(GtkWidget *w) {
    if (!w) return NULL;
    if (WEBKIT_IS_WEB_VIEW(w)) return w;
    if (GTK_IS_CONTAINER(w)) {
        GList *children = gtk_container_get_children(GTK_CONTAINER(w));
        for (GList *l = children; l != NULL; l = l->next) {
            GtkWidget *found = find_webview(GTK_WIDGET(l->data));
            if (found) {
                g_list_free(children);
                return found;
            }
        }
        g_list_free(children);
    }
    return NULL;
}

static void adjust_zoom(WebKitWebView *wv, double delta, gboolean reset) {
    double z = reset ? 1.0 : webkit_web_view_get_zoom_level(wv) + delta;
    if (z < 0.5) z = 0.5;
    if (z > 3.0) z = 3.0;
    webkit_web_view_set_zoom_level(wv, z);
}

static gboolean on_zoom_key_press(GtkWidget *widget, GdkEventKey *event, gpointer user_data) {
    (void)widget;
    WebKitWebView *wv = WEBKIT_WEB_VIEW(user_data);
    guint mods = event->state & gtk_accelerator_get_default_mod_mask();
    if (!(mods & GDK_CONTROL_MASK) || (mods & GDK_MOD1_MASK)) {
        return FALSE;
    }
    switch (event->keyval) {
    case GDK_KEY_plus:
    case GDK_KEY_equal:
    case GDK_KEY_KP_Add:
        adjust_zoom(wv, 0.1, FALSE);
        return TRUE;
    case GDK_KEY_minus:
    case GDK_KEY_underscore:
    case GDK_KEY_KP_Subtract:
        adjust_zoom(wv, -0.1, FALSE);
        return TRUE;
    case GDK_KEY_0:
    case GDK_KEY_KP_0:
        if (!(mods & GDK_SHIFT_MASK)) {
            adjust_zoom(wv, 0.0, TRUE);
            return TRUE;
        }
        break;
    }
    return FALSE;
}

static gboolean on_zoom_scroll(GtkWidget *widget, GdkEventScroll *event, gpointer user_data) {
    (void)widget;
    WebKitWebView *wv = WEBKIT_WEB_VIEW(user_data);
    guint mods = event->state & gtk_accelerator_get_default_mod_mask();
    if (mods != GDK_CONTROL_MASK) {
        return FALSE;
    }
    if (event->direction == GDK_SCROLL_UP) {
        adjust_zoom(wv, 0.1, FALSE);
        return TRUE;
    }
    if (event->direction == GDK_SCROLL_DOWN) {
        adjust_zoom(wv, -0.1, FALSE);
        return TRUE;
    }
    if (event->direction == GDK_SCROLL_SMOOTH) {
        gdouble dx = 0, dy = 0;
        if (gdk_event_get_scroll_deltas((GdkEvent *)event, &dx, &dy) && dy != 0) {
            adjust_zoom(wv, dy < 0 ? 0.1 : -0.1, FALSE);
            return TRUE;
        }
    }
    return FALSE;
}

static void open_external_navigation(WebKitNavigationAction *action) {
    if (!action) return;
    WebKitURIRequest *req = webkit_navigation_action_get_request(action);
    const char *uri = req ? webkit_uri_request_get_uri(req) : NULL;
    if (uri && (g_str_has_prefix(uri, "https://") || g_str_has_prefix(uri, "http://") || g_str_has_prefix(uri, "mailto:"))) {
        g_app_info_launch_default_for_uri(uri, NULL, NULL);
    }
}

static GtkWidget* on_create_web_view(WebKitWebView *wv, WebKitNavigationAction *action, gpointer user_data) {
    (void)wv;
    (void)user_data;
    open_external_navigation(action);
    return NULL;
}

static gboolean on_decide_policy(WebKitWebView *wv, WebKitPolicyDecision *decision, WebKitPolicyDecisionType decision_type, gpointer user_data) {
    (void)wv;
    (void)user_data;
    if (decision_type == WEBKIT_POLICY_DECISION_TYPE_NEW_WINDOW_ACTION) {
        WebKitNavigationPolicyDecision *nav_decision = WEBKIT_NAVIGATION_POLICY_DECISION(decision);
        open_external_navigation(webkit_navigation_policy_decision_get_navigation_action(nav_decision));
        webkit_policy_decision_ignore(decision);
        return TRUE;
    }
    return FALSE;
}

static gboolean on_decide_destination(WebKitDownload *download, const gchar *suggested_filename, gpointer user_data) {
    GtkWindow *parent = GTK_IS_WINDOW(user_data) ? GTK_WINDOW(user_data) : NULL;
    GtkWidget *dialog = gtk_file_chooser_dialog_new(
        "Save File",
        parent,
        GTK_FILE_CHOOSER_ACTION_SAVE,
        "_Cancel", GTK_RESPONSE_CANCEL,
        "_Save", GTK_RESPONSE_ACCEPT,
        NULL
    );
    GtkFileChooser *chooser = GTK_FILE_CHOOSER(dialog);
    gtk_file_chooser_set_do_overwrite_confirmation(chooser, TRUE);

    const gchar *downloads_dir = g_get_user_special_dir(G_USER_DIRECTORY_DOWNLOAD);
    if (!downloads_dir || !g_file_test(downloads_dir, G_FILE_TEST_IS_DIR)) {
        downloads_dir = g_get_home_dir();
    }
    if (downloads_dir) {
        gtk_file_chooser_set_current_folder(chooser, downloads_dir);
    }

    const gchar *raw_name = (suggested_filename && suggested_filename[0] != '\0') ? suggested_filename : "download";
    gchar *safe_name = g_path_get_basename(raw_name);
    if (safe_name && safe_name[0] != '\0' && g_strcmp0(safe_name, ".") != 0 && g_strcmp0(safe_name, "..") != 0 && g_strcmp0(safe_name, "/") != 0) {
        gtk_file_chooser_set_current_name(chooser, safe_name);
    } else {
        gtk_file_chooser_set_current_name(chooser, "download");
    }
    g_free(safe_name);

    gint res = gtk_dialog_run(GTK_DIALOG(dialog));
    if (res == GTK_RESPONSE_ACCEPT) {
        char *filename = gtk_file_chooser_get_filename(chooser);
        if (filename) {
            char *uri = g_filename_to_uri(filename, NULL, NULL);
            if (uri) {
                webkit_download_set_destination(download, uri);
                g_free(uri);
            } else {
                webkit_download_cancel(download);
            }
            g_free(filename);
        } else {
            webkit_download_cancel(download);
        }
    } else {
        webkit_download_cancel(download);
    }
    gtk_widget_destroy(dialog);
    return TRUE;
}

static void on_download_started(WebKitWebContext *context, WebKitDownload *download, gpointer user_data) {
    (void)context;
    g_signal_connect(download, "decide-destination", G_CALLBACK(on_decide_destination), user_data);
}

static gboolean install_zoom_idle(gpointer user_data) {
    (void)user_data;
    GList *toplevels = gtk_window_list_toplevels();
    for (GList *l = toplevels; l != NULL; l = l->next) {
        GtkWidget *win = GTK_WIDGET(l->data);
        if (g_object_get_data(G_OBJECT(win), "litecode-zoom-installed")) {
            continue;
        }
        GtkWidget *wv = find_webview(win);
        if (wv) {
            g_object_set_data(G_OBJECT(win), "litecode-zoom-installed", GINT_TO_POINTER(1));
            WebKitSettings *settings = webkit_web_view_get_settings(WEBKIT_WEB_VIEW(wv));
            if (settings) {
                webkit_settings_set_javascript_can_open_windows_automatically(settings, TRUE);
            }
            WebKitWebContext *ctx = webkit_web_view_get_context(WEBKIT_WEB_VIEW(wv));
            if (ctx && !g_object_get_data(G_OBJECT(ctx), "litecode-download-installed")) {
                g_object_set_data(G_OBJECT(ctx), "litecode-download-installed", GINT_TO_POINTER(1));
                g_signal_connect(ctx, "download-started", G_CALLBACK(on_download_started), win);
            }
            g_signal_connect(win, "key-press-event", G_CALLBACK(on_zoom_key_press), wv);
            g_signal_connect(wv, "scroll-event", G_CALLBACK(on_zoom_scroll), wv);
            g_signal_connect(wv, "decide-policy", G_CALLBACK(on_decide_policy), NULL);
            g_signal_connect(wv, "create", G_CALLBACK(on_create_web_view), NULL);
        }
    }
    g_list_free(toplevels);
    return G_SOURCE_REMOVE;
}

static void schedule_install_zoom(void) {
    g_idle_add(install_zoom_idle, NULL);
}
*/
import "C"

func enableWebViewZoom() {
	C.schedule_install_zoom()
}
