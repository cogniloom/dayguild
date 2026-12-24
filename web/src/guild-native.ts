import { request } from './api.js';
import { toast } from './ui.js';

type Platform='ios'|'android';
type Message='enable'|'disable'|`ready:${string}`;
interface PushBridge {postMessage:(command:Message)=>void}
type BridgeWindow = Window & {
    webkit?: {messageHandlers?:{dayguildPush?:PushBridge}};
    DayguildPush?:PushBridge;
    dayguildNativeState?:(enabled:boolean)=>void;
    dayguildNativeToken?:(platform:Platform,token:string,remove?:boolean,expectedUserID?:string)=>Promise<boolean>;
};

let bridge:PushBridge|undefined;
let enabled=false;
let didDisable:(()=>void)|undefined;
export function nativeAvailable() {return !!bridge;}
export function nativeEnabled() {return enabled;}
export function nativeRequest(enable:boolean) {bridge?.postMessage(enable?'enable':'disable');}

export function nativeReady(userId:string) {
    const host=window as BridgeWindow;
    bridge=host.webkit?.messageHandlers?.dayguildPush || host.DayguildPush;
    if(!bridge)return;
    host.dayguildNativeState=(active)=>{
        enabled=active;
        if(!active)didDisable?.();
        const button=document.querySelector<HTMLElement>('[data-guild-action="native"]');
        if(button)button.textContent=enabled?'Disable on this device':'Enable on this device';
    };
    host.dayguildNativeToken=async(platform,token,remove=false,expectedUserID)=>{
        if(expectedUserID!==userId || !token || !['ios','android'].includes(platform))return false;
        try {
            await request('/guild/native','POST',{platform,token,remove});
            host.dayguildNativeState?.(!remove);
            return true;
        } catch {
            toast('Unable to update device notifications. Check your connection.','error');
            return false;
        }
    };
    bridge.postMessage(`ready:${userId}`);
}

export async function nativeSignOut() {
    if(!bridge)return;
    const pending=enabled?new Promise<void>(resolve=>{
        didDisable=resolve;
        setTimeout(resolve,2000);
    }):undefined;
    nativeRequest(false);
    await pending;
    didDisable=undefined;
}
