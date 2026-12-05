// Periscope window control: what `periscope view` needs from GNOME Shell on Wayland, where only the
// compositor can move other windows or change their opacity. It exposes a narrow D-Bus interface on
// gnome-shell's own session-bus connection (destination org.gnome.Shell), mirroring periscope's
// internal/desk primitives, and does nothing on its own: no eval, no input, no screen capture.
// Disabling it puts every window it touched back as it was.
import Gio from 'gi://Gio';
import GLib from 'gi://GLib';
import Meta from 'gi://Meta';
import {Extension} from 'resource:///org/gnome/shell/extensions/extension.js';

const PATH = '/com/github/crl_sdn_vpz/Periscope';
const API = 2; // bump on incompatible changes; internal/gnome checks it (1: a pre-release Place() interface)

const IFACE = `<node>
  <interface name="com.github.crl_sdn_vpz.Periscope">
    <method name="Version"><arg type="u" direction="out" name="api"/></method>
    <method name="Windows"><arg type="s" direction="out" name="json"/></method>
    <method name="Monitors"><arg type="s" direction="out" name="json"/></method>
    <method name="SetOpacity">
      <arg type="u" direction="in" name="id"/><arg type="d" direction="in" name="opacity"/>
      <arg type="b" direction="out" name="found"/>
    </method>
    <method name="SetState">
      <arg type="u" direction="in" name="id"/><arg type="b" direction="in" name="add"/>
      <arg type="as" direction="in" name="states"/>
    </method>
    <method name="MoveResize">
      <arg type="u" direction="in" name="id"/>
      <arg type="i" direction="in" name="x"/><arg type="i" direction="in" name="y"/>
      <arg type="i" direction="in" name="width"/><arg type="i" direction="in" name="height"/>
    </method>
    <signal name="WindowsChanged"/>
  </interface>
</node>`;

// Window types by the names the X11 backend uses (_NET_WM_WINDOW_TYPE_<NAME>).
const TYPES = new Map([
    [Meta.WindowType.NORMAL, 'NORMAL'], [Meta.WindowType.DESKTOP, 'DESKTOP'],
    [Meta.WindowType.DOCK, 'DOCK'], [Meta.WindowType.DIALOG, 'DIALOG'],
    [Meta.WindowType.MODAL_DIALOG, 'DIALOG'], [Meta.WindowType.TOOLBAR, 'TOOLBAR'],
    [Meta.WindowType.MENU, 'MENU'], [Meta.WindowType.UTILITY, 'UTILITY'],
    [Meta.WindowType.SPLASHSCREEN, 'SPLASH'],
]);

// Window ids on the interface are mutter's 64-bit ids cut to 32 bits, like X11 window ids. Mutter's
// ids are a random base plus a counter, so the low 32 bits stay unique among live windows.
const shortId = w => w.get_id() % 4294967296;

function windowById(id) {
    return global.display.list_all_windows().find(w => shortId(w) === id) ?? null;
}

// Maximize API: GNOME 49 (mutter 17) replaced get_maximized()/unmaximize(flags) with
// is_maximized()/unmaximize(); the extension supports both.
function isMaximized(w) {
    return typeof w.is_maximized === 'function' ? w.is_maximized() : w.get_maximized() !== 0;
}

function unmaximize(w) {
    try {
        w.unmaximize(); // GNOME 49+
    } catch (e) {
        w.unmaximize(Meta.MaximizeFlags.BOTH); // GNOME 45-48: "too few arguments" above
    }
}

function maximize(w) {
    try {
        w.maximize();
    } catch (e) {
        w.maximize(Meta.MaximizeFlags.BOTH);
    }
}

class Service {
    constructor() {
        this._faded = new Set(); // windows whose opacity we changed
        this._below = new Map(); // window -> {type, unmanaged}: kept below every other window
        this._pending = null; // a MoveResize waiting for the window to leave fullscreen
        this._signals = [];
        this._dbus = Gio.DBusExportedObject.wrapJSObject(IFACE, this);
        this._dbus.export(Gio.DBus.session, PATH);
        const changed = () => this._dbus.emit_signal('WindowsChanged', null);
        this._signals.push([global.display, global.display.connect('window-created', changed)]);
        this._signals.push([global.window_manager, global.window_manager.connect('destroy', changed)]);
    }

    destroy() {
        for (const [obj, id] of this._signals)
            obj.disconnect(id);
        this._signals = [];
        for (const w of this._faded)
            w.get_compositor_private()?.set_opacity(255);
        this._faded.clear();
        this._cancelPending();
        for (const w of [...this._below.keys()])
            this._unbelow(w);
        this._dbus.unexport();
    }

    Version() {
        return API;
    }

    Windows() {
        const out = [];
        const all = global.display.list_all_windows();
        const stack = global.display.sort_windows_by_stacking(all);
        for (const w of all) {
            const r = w.get_frame_rect();
            // Not a window anyone sees: override-redirect popups, and size-less surfaces (on GNOME 46
            // mpv owns a 0x0 one besides its video window).
            if (w.is_override_redirect() || r.width === 0 || r.height === 0)
                continue;
            const actor = w.get_compositor_private();
            const cls = w.get_wm_class() ?? w.get_sandboxed_app_id() ?? '';
            const inst = w.get_wm_class_instance() ?? cls;
            const below = this._below.get(w);
            out.push({
                id: shortId(w),
                title: w.get_title() ?? '',
                class: `"${inst}", "${cls}"`, // like xprop's WM_CLASS, so overlay_include/exclude carry over
                types: [below ? below.typeName : (TYPES.get(w.get_window_type()) ?? 'NORMAL')],
                below: Boolean(below),
                x: r.x, y: r.y, w: r.width, h: r.height,
                monitor: w.get_monitor(),
                workspace: w.is_on_all_workspaces() ? -1 : (w.get_workspace()?.index() ?? -1),
                opacity: actor ? actor.get_opacity() / 255 : 1,
                layer: w.get_layer(), // Meta.StackLayer: 0 desktop, 2 normal, 4 top...
                stack: stack.indexOf(w), // 0 = bottom
            });
        }
        return JSON.stringify(out);
    }

    Monitors() {
        const d = global.display;
        const names = new Map();
        try { // connector names (DP-1, eDP-1...) are nice to have, not needed
            for (const lm of global.backend.get_monitor_manager().get_logical_monitors()) {
                const ms = lm.get_monitors();
                if (ms.length > 0)
                    names.set(lm.get_number(), ms[0].get_connector());
            }
        } catch (e) {}
        const out = [];
        for (let i = 0; i < d.get_n_monitors(); i++) {
            const r = d.get_monitor_geometry(i);
            out.push({index: i, name: names.get(i) ?? `monitor-${i}`, primary: i === d.get_primary_monitor(),
                x: r.x, y: r.y, w: r.width, h: r.height});
        }
        return JSON.stringify(out);
    }

    SetOpacity(id, opacity) {
        const w = windowById(id);
        const actor = w?.get_compositor_private();
        if (!actor)
            return false;
        const v = Math.round(Math.max(0, Math.min(1, opacity)) * 255);
        actor.set_opacity(v);
        if (v >= 255)
            this._faded.delete(w);
        else
            this._faded.add(w);
        return true;
    }

    // SetState adds or removes the window states periscope uses on X11 (_NET_WM_STATE names):
    // below, above, fullscreen, maximized_vert/maximized_horz; skip_taskbar is accepted and ignored.
    SetState(id, add, states) {
        const w = this._window(id);
        for (const s of states) {
            switch (s) {
            case 'below':
                if (add)
                    this._makeBelow(w);
                else
                    this._unbelow(w);
                break;
            case 'above':
                if (add)
                    w.make_above();
                else
                    w.unmake_above();
                break;
            case 'fullscreen':
                if (add)
                    w.make_fullscreen();
                else if (w.is_fullscreen())
                    w.unmake_fullscreen();
                break;
            case 'maximized_vert':
            case 'maximized_horz':
                if (add)
                    maximize(w);
                else if (isMaximized(w))
                    unmaximize(w);
                break;
            case 'skip_taskbar': // a below window is in the desktop layer, out of the window list
                break;
            default:
                throw new Error(`unknown window state ${s}`);
            }
        }
    }

    // MoveResize places a window's frame, kept inside the monitor's work area (not under the top bar
    // or a dock). On Wayland leaving fullscreen is asynchronous: the client commits its restored size
    // later and mutter re-places the window then, undoing a move made right away. So the frame is set
    // again on each size change while the window settles (up to 1 s).
    MoveResize(id, x, y, width, height) {
        const w = this._window(id);
        this._cancelPending();
        const monitor = monitorAt(x + width / 2, y + height / 2) ?? w.get_monitor();
        const r = fit({x, y, width, height}, w.get_work_area_for_monitor(monitor));
        const place = () => w.move_resize_frame(false, r.x, r.y, r.width, r.height);
        const settle = !w.is_fullscreen() && !isMaximized(w) ? [] : [
            w.connect('size-changed', place),
            w.connect('position-changed', () => {
                const f = w.get_frame_rect();
                if (f.x !== r.x || f.y !== r.y)
                    place();
            }),
        ];
        if (w.is_fullscreen())
            w.unmake_fullscreen();
        if (isMaximized(w))
            unmaximize(w);
        place();
        if (settle.length === 0)
            return;
        const timeout = GLib.timeout_add(GLib.PRIORITY_DEFAULT, 1000, () => {
            this._pending = null;
            for (const sid of settle)
                w.disconnect(sid);
            return GLib.SOURCE_REMOVE;
        });
        this._pending = {w, ids: settle, timeout};
    }

    _window(id) {
        const w = windowById(id);
        if (!w)
            throw new Error(`no window ${id}`);
        return w;
    }

    // Wayland has no "keep below" state. GNOME 48+ can move the window into the desktop layer, which
    // stays under every normal window, focused or fullscreen; the real type comes back with _unbelow
    // (or when the extension is disabled). Older GNOME has no set_type: the window is lowered, and
    // lowered again each time something raises it (clicking it, for one).
    _makeBelow(w) {
        w.unmake_above(); // "above" (from pip or full) would beat the desktop layer
        if (!this._below.has(w)) {
            const type = w.get_window_type();
            const entry = {type, typeName: TYPES.get(type) ?? 'NORMAL', ids: []};
            entry.ids.push(w.connect('unmanaged', () => this._below.delete(w)));
            if (typeof w.set_type === 'function') {
                w.set_type(Meta.WindowType.DESKTOP);
                entry.typed = true;
            } else {
                entry.ids.push(w.connect('raised', () => {
                    GLib.idle_add(GLib.PRIORITY_DEFAULT, () => {
                        if (this._below.has(w))
                            w.lower();
                        return GLib.SOURCE_REMOVE;
                    });
                }));
            }
            this._below.set(w, entry);
        }
        w.lower();
    }

    _unbelow(w) {
        const b = this._below.get(w);
        if (!b)
            return;
        this._below.delete(w);
        for (const id of b.ids)
            w.disconnect(id);
        if (b.typed)
            w.set_type(b.type);
    }

    _cancelPending() {
        if (!this._pending)
            return;
        const {w, ids, timeout} = this._pending;
        this._pending = null;
        GLib.source_remove(timeout);
        for (const sid of ids)
            w.disconnect(sid);
    }
}

// monitorAt returns the index of the monitor holding the point, or null.
function monitorAt(px, py) {
    const d = global.display;
    for (let i = 0; i < d.get_n_monitors(); i++) {
        const m = d.get_monitor_geometry(i);
        if (px >= m.x && px < m.x + m.width && py >= m.y && py < m.y + m.height)
            return i;
    }
    return null;
}

// fit keeps r inside area: moved in when it fits, else cut to it.
function fit(r, area) {
    const width = Math.min(r.width, area.width), height = Math.min(r.height, area.height);
    const x = Math.min(Math.max(r.x, area.x), area.x + area.width - width);
    const y = Math.min(Math.max(r.y, area.y), area.y + area.height - height);
    return {x, y, width, height};
}

export default class PeriscopeExtension extends Extension {
    enable() {
        this._service = new Service();
    }

    disable() {
        this._service?.destroy();
        this._service = null;
    }
}
