const { randomBytes } = require("node:crypto");
const manifest = require("./package.json");
const { createTranslator } = require("./localization");

const SEEN_KEY = "lugo.onboarding.offered.v1";
const MAIN_KEYS = [
	"diagnostics.undefinedGlobals", "diagnostics.implicitGlobals", "diagnostics.unused.local",
	"diagnostics.unused.parameter", "diagnostics.shadowing", "diagnostics.typeCheck",
	"features.formatting", "features.formatOpinionated", "inlayHints.parameterNames",
	"features.codeLens", "completion.suggestFunctionParams", "telemetry.enabled",
];
const properties = Object.assign({}, ...manifest.contributes.configuration.map(group => group.properties));

function settings(config, translate = createTranslator()) {
	const localize = value => /^%[^%]+%$/.test(value) ? translate(value.slice(1, -1)) : value;
	return manifest.contributes.configuration.map(group => ({
		title: localize(group.title).replace(/^Lugo\s*:\s*/, ""),
		items: Object.entries(group.properties).map(([fullKey, schema]) => {
			const key = fullKey.slice(5);
			const inspected = config.inspect(key);
			return { key, type: schema.type, minimum: schema.minimum, description: localize(schema.markdownDescription || ""), value: inspected?.globalValue ?? inspected?.defaultValue, main: MAIN_KEYS.includes(key) };
		}),
	}));
}

function validValue(schema, value) {
	if (schema.type === "boolean") return typeof value === "boolean";
	if (schema.type === "string") return typeof value === "string";
	if (schema.type === "integer") return Number.isInteger(value) && (schema.minimum === undefined || value >= schema.minimum);
	if (schema.type === "array") return Array.isArray(value) && (schema.items?.type !== "string" || value.every(item => typeof item === "string"));
	if (schema.type === "object") return value !== null && typeof value === "object" && !Array.isArray(value);
	return false;
}

function page(groups, nonce, cspSource) {
	const data = JSON.stringify(groups).replace(/</g, "\\u003c");
	return `<!DOCTYPE html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src ${cspSource} 'unsafe-inline'; script-src 'nonce-${nonce}';"><title>Configure Lugo</title>
<style>
*{box-sizing:border-box}body{margin:0;color:var(--vscode-foreground);background:var(--vscode-editor-background);font:var(--vscode-font-size) var(--vscode-font-family);line-height:1.5}main{max-width:1120px;margin:auto;padding:48px 40px 80px}header{display:grid;grid-template-columns:minmax(0,1fr) minmax(240px,320px);gap:40px;align-items:center;margin-bottom:40px}.brand{display:flex;align-items:center;gap:8px;color:var(--vscode-textLink-foreground);font-weight:600}.brand-mark{font-family:var(--vscode-editor-font-family,monospace);font-size:16px}h1{font-size:32px;line-height:1.2;font-weight:500;margin:20px 0 12px}header p,.intro,.hint{color:var(--vscode-descriptionForeground)}header p{font-size:14px;max-width:480px;margin:0}.code{margin:0;padding:16px 20px;background:var(--vscode-textCodeBlock-background,var(--vscode-editorWidget-background));border:1px solid var(--vscode-panel-border);border-radius:8px;font:12px/1.7 var(--vscode-editor-font-family,monospace);overflow:auto;color:var(--vscode-foreground)}.code span{color:var(--vscode-textLink-foreground)}nav{display:flex;gap:4px;flex-wrap:wrap;border-bottom:1px solid var(--vscode-panel-border);margin-bottom:32px}nav button{font:inherit;background:transparent;color:var(--vscode-descriptionForeground);border:0;border-bottom:2px solid transparent;padding:12px 16px;cursor:pointer}nav button.active{border-color:var(--vscode-focusBorder);color:var(--vscode-foreground)}.number{font:12px var(--vscode-editor-font-family,monospace);margin-inline-end:8px;color:var(--vscode-descriptionForeground)}h2{font-size:22px;font-weight:500;line-height:1.25;margin:0 0 8px}h3{font-size:15px;font-weight:600;margin:0}.intro{margin:0;max-width:620px}.group{margin-top:32px}.group-heading{display:flex;justify-content:space-between;align-items:baseline;gap:16px;margin-bottom:8px}.group-count{font:12px var(--vscode-editor-font-family,monospace);color:var(--vscode-descriptionForeground)}.settings{border-top:1px solid var(--vscode-panel-border)}.setting{display:grid;grid-template-columns:minmax(0,1fr) minmax(160px,35%);gap:24px;padding:16px 0;border-bottom:1px solid var(--vscode-panel-border);align-items:start}.setting.boolean{grid-template-columns:minmax(0,1fr) auto;align-items:center}.setting-copy{min-width:0}.setting label{font-weight:500;line-height:1.4;cursor:pointer}.setting p{margin:4px 0 0;color:var(--vscode-descriptionForeground);font-size:12px;line-height:1.5;overflow-wrap:anywhere;max-width:66ch}.setting input[type=checkbox]{width:18px;height:18px;accent-color:var(--vscode-checkbox-selectBackground,var(--vscode-focusBorder));margin:0 4px;cursor:pointer}.setting input:not([type=checkbox]),textarea{width:100%;padding:8px;color:var(--vscode-input-foreground);background:var(--vscode-input-background);border:1px solid var(--vscode-input-border,var(--vscode-panel-border));border-radius:4px;font:inherit;min-width:0}textarea{min-height:96px;font:12px/1.5 var(--vscode-editor-font-family,monospace);resize:vertical}.field-error{color:var(--vscode-errorForeground);font-size:12px;margin-top:4px}details.group{border-bottom:1px solid var(--vscode-panel-border);padding-bottom:8px}details summary{cursor:pointer;min-height:44px;display:flex;align-items:center;gap:12px;font-size:15px;font-weight:600;list-style:none}details summary::-webkit-details-marker{display:none}details summary::before{content:'›';font-size:20px;color:var(--vscode-descriptionForeground)}details[open] summary::before{content:'⌄'}details summary .group-count{margin-inline-start:auto;font-weight:400}.actions{display:flex;gap:8px;margin-top:32px;flex-wrap:wrap}.actions button{min-height:36px;padding:8px 16px;cursor:pointer;border:1px solid transparent;border-radius:4px;background:var(--vscode-button-background);color:var(--vscode-button-foreground);font:inherit}.actions button:hover{background:var(--vscode-button-hoverBackground)}.actions .secondary{background:var(--vscode-button-secondaryBackground);color:var(--vscode-button-secondaryForeground)}.actions .secondary:hover{background:var(--vscode-button-secondaryHoverBackground)}button:focus-visible,input:focus-visible,textarea:focus-visible,summary:focus-visible{outline:2px solid var(--vscode-focusBorder);outline-offset:2px}#status{margin-top:16px;color:var(--vscode-errorForeground);white-space:pre-wrap}.hint{font-size:12px;margin-top:24px}@media(max-width:680px){main{padding:32px 20px 64px}header{grid-template-columns:1fr;gap:24px}h1{font-size:28px}.code{max-width:420px}.setting:not(.boolean){grid-template-columns:1fr;gap:8px}nav button{padding:12px 8px}}
</style></head><body><main><header><div><div class="brand"><span class="brand-mark" aria-hidden="true">{ }</span> Lugo <span> / </span> Lua language server</div><h1>Configure Lugo for your Lua projects</h1><p>Choose your essentials, then adjust the details when you need them</p></div><pre class="code" aria-hidden="true"><span>local</span> function greet(name)
    print(<span>"Hello, "</span> .. name)
<span>end</span>

greet(<span>"Lua"</span>)</pre></header><nav aria-label="Setup steps"><button type="button" data-step="0"><span class="number">01</span>Essentials</button><button type="button" data-step="1"><span class="number">02</span>Advanced</button><button type="button" data-step="2"><span class="number">03</span>Finish</button></nav><section id="content"></section><div id="status" role="status" aria-live="polite"></div><p class="hint">Changes apply to your user settings. Workspace settings may override them.</p></main>
<script nonce="${nonce}">
const vscode=acquireVsCodeApi(), groups=${data};
let step=0; const values=Object.fromEntries(groups.flatMap(g=>g.items.map(i=>[i.key,i.value]))); const content=document.querySelector('#content'), status=document.querySelector('#status');
const labels={'diagnostics.undefinedGlobals':'Undefined globals','diagnostics.implicitGlobals':'Implicit globals','diagnostics.unused.local':'Unused local variables','diagnostics.unused.parameter':'Unused parameters','diagnostics.shadowing':'Variable shadowing','diagnostics.typeCheck':'Strict type checking','features.formatting':'Lua formatter','features.formatOpinionated':'Opinionated formatting','inlayHints.parameterNames':'Parameter name hints','features.codeLens':'Reference counts','completion.suggestFunctionParams':'Function parameters in completions','telemetry.enabled':'Anonymous telemetry and crash reports'};
function element(tag,text,cls){const e=document.createElement(tag);if(text)e.textContent=text;if(cls)e.className=cls;return e}
function labelFor(key){if(labels[key])return labels[key];const parts=key.split('.');return parts.map(part=>part.replace(/([a-z])([A-Z])/g,'$1 $2').replace(/([A-Z])([A-Z][a-z])/g,'$1 $2')).join(' / ').replace(/^./,c=>c.toUpperCase())}
function description(text){return text.replace(/#(lugo[.][^#]+)#/g,'$1').replace(/\x60/g,'').replace(/[*][*]/g,'')}
function go(next){step=next;render();const heading=content.querySelector('h2');heading.focus()}
function render(){status.textContent='';document.querySelectorAll('nav button').forEach(b=>{b.classList.toggle('active',Number(b.dataset.step)===step);b.setAttribute('aria-current',Number(b.dataset.step)===step?'step':'false')});content.replaceChildren();
const title=element('h2',step===0?'The essentials':step===1?'Advanced settings':'Ready to save');title.tabIndex=-1;content.append(title,element('p',step===0?'Start with the settings you are most likely to use. Your current user settings are selected.':step===1?'Explore the remaining settings by category, or skip this step.':'Save your choices now. You can reopen this page from the command palette.','intro'));
if(step<2)for(const group of groups){const items=group.items.filter(i=>step===0?i.main:!i.main);if(!items.length)continue;const section=element(step===1?'details':'section',null,'group');if(step===1){const summary=element('summary');summary.append(element('span',group.title),element('span',String(items.length),'group-count'));section.append(summary)}else{const head=element('div',null,'group-heading');head.append(element('h3',group.title),element('span',String(items.length),'group-count'));section.append(head)}const list=element('div',null,'settings');for(const item of items){const row=element('div',null,'setting'+(item.type==='boolean'?' boolean':'')),copy=element('div',null,'setting-copy'),label=element('label',labelFor(item.key));const id='setting-'+item.key;label.htmlFor=id;copy.append(label);if(item.description){const desc=element('p',description(item.description));desc.id=id+'-description';copy.append(desc)}let input;if(item.type==='boolean'){input=document.createElement('input');input.type='checkbox';input.checked=values[item.key]===true;input.addEventListener('change',()=>values[item.key]=input.checked)}else{input=document.createElement(item.type==='array'||item.type==='object'?'textarea':'input');if(item.type==='integer'){input.type='number';if(item.minimum!==undefined)input.min=item.minimum}input.value=typeof values[item.key]==='object'?JSON.stringify(values[item.key],null,2):values[item.key]??'';input.addEventListener('input',()=>{values[item.key]=input.value;input.removeAttribute('aria-invalid')})}input.id=id;if(item.description)input.setAttribute('aria-describedby',id+'-description');row.append(copy,input);list.append(row)}section.append(list);content.append(section)}
const actions=element('div',null,'actions');function action(text,fn,secondary){const b=element('button',text,secondary?'secondary':'');b.type='button';b.onclick=fn;actions.append(b)}if(step>0)action('Back',()=>go(step-1),true);if(step===0){action('Continue',()=>go(1));action('Skip advanced',()=>go(2),true)}if(step===1){action('Continue',()=>go(2));action('Skip advanced',()=>go(2),true)}if(step===2)action('Save and finish',save);content.append(actions)}
function save(){const changes={};for(const item of groups.flatMap(g=>g.items)){let value=values[item.key];try{if((item.type==='array'||item.type==='object')&&typeof value==='string')value=JSON.parse(value);if(item.type==='integer'&&typeof value==='string'){if(value.trim()==='')throw Error('Enter a number');value=Number(value)}if(item.type==='integer'&&(!Number.isInteger(value)||(item.minimum!==undefined&&value<item.minimum)))throw Error('Enter a whole number'+(item.minimum!==undefined?' of at least '+item.minimum:''));if(item.type==='array'&&!Array.isArray(value))throw Error('Enter a JSON array');if(item.type==='object'&&(!value||Array.isArray(value)||typeof value!=='object'))throw Error('Enter a JSON object');if(JSON.stringify(value)!==JSON.stringify(item.value))changes[item.key]=value}catch(e){go(item.main?0:1);const input=document.getElementById('setting-'+item.key);const section=input.closest('details');if(section)section.open=true;input.setAttribute('aria-invalid','true');input.setAttribute('aria-describedby',((input.getAttribute('aria-describedby')||'')+' status').trim());status.textContent='Check '+labelFor(item.key)+': '+e.message;input.focus();return}}vscode.postMessage({type:'save',changes})}
document.querySelectorAll('nav button').forEach(b=>b.onclick=()=>go(Number(b.dataset.step)));window.addEventListener('message',e=>{if(e.data.type==='error')status.textContent=e.data.message});render();
</script></body></html>`;
}

function registerOnboarding(vscode, context) {
	let panel;
	function open() {
		if (panel) { panel.reveal(); return; }
		panel = vscode.window.createWebviewPanel("lugo.setup", "Welcome to Lugo", vscode.ViewColumn.Active, { enableScripts: true });
		const current = panel;
		const config = vscode.workspace.getConfiguration("lugo");
		const nonce = randomBytes(16).toString("hex");
		current.webview.html = page(settings(config, createTranslator(vscode.env?.language)), nonce, current.webview.cspSource);
		current.onDidDispose(() => { if (panel === current) panel = undefined; });
		current.webview.onDidReceiveMessage(async message => {
			if (message?.type !== "save" || !message.changes || typeof message.changes !== "object" || Array.isArray(message.changes)) return;
			const entries = Object.entries(message.changes);
			for (const [key, value] of entries) {
				const schema = properties[`lugo.${key}`];
				if (!schema || !validValue(schema, value)) { void current.webview.postMessage({ type: "error", message: `Invalid value for ${key}. Check its type and minimum value.` }); return; }
			}
			try {
				for (const [key, value] of entries) await config.update(key, value, vscode.ConfigurationTarget.Global);
				current.dispose();
				void vscode.window.showInformationMessage("Lugo setup complete. Run ‘Lugo: Configure Lugo’ to revisit it.");
			} catch (error) {
				void current.webview.postMessage({ type: "error", message: `Could not save settings: ${error.message}` });
			}
		});
	}
	context.subscriptions.push(vscode.commands.registerCommand("lugo.setup", open));
	if (!context.globalState.get(SEEN_KEY)) {
		void context.globalState.update(SEEN_KEY, true).then(open).catch(() => vscode.window.showErrorMessage("Lugo setup could not be opened. Run ‘Lugo: Configure Lugo’ to try again."));
	}
}

module.exports = { registerOnboarding, settings, validValue, page };
