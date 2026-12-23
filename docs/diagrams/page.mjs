// The HTML page each diagram is rendered in: fonts and text styles.
import { C } from './engine.mjs';

const CSS = `
text{fill:${C.ink};font:400 12px "Open Sans",sans-serif}
.h{font:700 21px Montserrat,sans-serif}.st{font:400 13.5px "Open Sans",sans-serif;fill:${C.mute}}
.t{font:700 14px Montserrat,sans-serif}.ft{font:600 15px Montserrat,sans-serif}.ts{font:400 12px "Open Sans",sans-serif;fill:${C.mute}}
.m{fill:${C.mute}}.k{fill:${C.mute}}.v{font:500 11.5px "Roboto Mono",monospace;fill:${C.ink}}.vb{fill:${C.bgp}}
.hd{font:600 12px "Open Sans",sans-serif;fill:${C.btext}}.okt{fill:${C.ok}}.amt{fill:${C.amber}}
.pa{font:500 11.5px "Roboto Mono",monospace}.pl{font:400 11.5px "Open Sans",sans-serif}
.bd{font:600 11px "Open Sans",sans-serif}.lb{font:600 11.5px "Open Sans",sans-serif}.ad{font:500 11.5px "Roboto Mono",monospace}
.bl{font:700 12.5px Montserrat,sans-serif;fill:${C.ink}}.bls{font:400 12px "Open Sans",sans-serif;fill:${C.mute}}.lg{font:400 12px "Open Sans",sans-serif;fill:${C.ink}}`;

export const page = svg => `<!DOCTYPE html><html><head><meta charset="utf-8">
<link href="https://fonts.googleapis.com/css2?family=Montserrat:wght@600;700&family=Open+Sans:wght@400;600&family=Roboto+Mono:wght@500&display=block" rel="stylesheet">
<style>html,body{margin:0;background:${C.bg}}svg{display:block}${CSS}</style></head><body>${svg}</body></html>`;

