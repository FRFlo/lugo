const { randomBytes } = require("node:crypto");
const manifest = require("./package.json");

const SEEN_KEY = "lugo.onboarding.offered.v1";
const MAIN_KEYS = [
	"diagnostics.undefinedGlobals", "diagnostics.implicitGlobals", "diagnostics.unused.local",
	"diagnostics.unused.parameter", "diagnostics.shadowing", "diagnostics.typeCheck",
	"features.formatting", "features.formatOpinionated", "inlayHints.parameterNames",
	"features.codeLens", "completion.suggestFunctionParams", "telemetry.enabled",
];
const properties = Object.assign({}, ...manifest.contributes.configuration.map(group => group.properties));

function settings(config) {
	return manifest.contributes.configuration.map(group => ({
		title: group.title.replace("Lugo: ", ""),
		items: Object.entries(group.properties).map(([fullKey, schema]) => {
			const key = fullKey.slice(5);
			const inspected = config.inspect(key);
			return { key, type: schema.type, minimum: schema.minimum, description: schema.markdownDescription || "", value: inspected?.globalValue ?? inspected?.defaultValue, main: MAIN_KEYS.includes(key) };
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
	return `<!DOCTYPE html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src ${cspSource} 'unsafe-inline'; script-src 'nonce-${nonce}';"><title>Welcome to Lugo</title>
<style>
*{box-sizing:border-box}body{margin:0;color:var(--vscode-foreground);background:var(--vscode-editor-background);font:var(--vscode-font-size) var(--vscode-font-family)}main{max-width:980px;margin:auto;padding:60px 32px 80px}header{margin-bottom:38px}.eyebrow{color:var(--vscode-textLink-foreground);font-weight:600;letter-spacing:.08em;text-transform:uppercase;font-size:11px}h1{font-size:36px;line-height:1.15;margin:12px 0}header p{font-size:15px;max-width:650px;color:var(--vscode-descriptionForeground);line-height:1.6}nav{display:flex;gap:8px;flex-wrap:wrap;border-bottom:1px solid var(--vscode-panel-border);margin-bottom:28px}nav button{background:transparent;color:var(--vscode-descriptionForeground);border:0;border-bottom:2px solid transparent;padding:12px;cursor:pointer}nav button.active{border-color:var(--vscode-focusBorder);color:var(--vscode-foreground)}h2{font-size:22px;margin:0 0 8px}h3{font-size:15px;margin:28px 0 10px}.intro{color:var(--vscode-descriptionForeground);line-height:1.5}.grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(100%,300px),1fr));gap:10px}.setting{border:1px solid var(--vscode-panel-border);border-radius:5px;padding:14px;min-width:0}.setting label{display:flex;gap:9px;align-items:flex-start;font-weight:600;line-height:1.4}.setting p{margin:8px 0 0;color:var(--vscode-descriptionForeground);line-height:1.45;font-size:12px;overflow-wrap:anywhere}input[type=checkbox]{accent-color:var(--vscode-focusBorder);margin:2px 0}input:not([type=checkbox]),textarea{width:100%;margin-top:9px;padding:7px;color:var(--vscode-input-foreground);background:var(--vscode-input-background);border:1px solid var(--vscode-input-border,transparent);font:inherit}textarea{min-height:100px;font-family:var(--vscode-editor-font-family);resize:vertical}button:focus-visible,input:focus-visible,textarea:focus-visible{outline:1px solid var(--vscode-focusBorder);outline-offset:2px}.actions{display:flex;gap:10px;margin-top:30px;flex-wrap:wrap}.actions button{padding:9px 16px;cursor:pointer;border:0;background:var(--vscode-button-background);color:var(--vscode-button-foreground)}.actions .secondary{background:var(--vscode-button-secondaryBackground);color:var(--vscode-button-secondaryForeground)}#status{margin-top:15px;color:var(--vscode-errorForeground);white-space:pre-wrap} .hint{color:var(--vscode-descriptionForeground);font-size:12px;margin-top:18px}
</style></head><body><main><header><div class="eyebrow">Lugo · Lua language server</div><h1>Make Lugo yours.</h1><p>Set up the essentials for your Lua projects, then explore advanced options whenever you need them.</p></header><nav aria-label="Setup steps"><button data-step="0">1 &nbsp; Essentials</button><button data-step="1">2 &nbsp; Advanced</button><button data-step="2">3 &nbsp; Finish</button></nav><section id="content"></section><div id="status" role="status" aria-live="polite"></div><p class="hint">Changes are saved to your user settings. Workspace settings can override them.</p></main>
<script nonce="${nonce}">
const vscode=acquireVsCodeApi(), groups=${data};
let step=0; const values=Object.fromEntries(groups.flatMap(g=>g.items.map(i=>[i.key,i.value]))); const initial=JSON.stringify(values); const content=document.querySelector('#content'), status=document.querySelector('#status');
function element(tag, text, cls){const e=document.createElement(tag);if(text)e.textContent=text;if(cls)e.className=cls;return e}
function labelFor(key){return key.replace(/([A-Z])/g,' $1').replace(/[.]/g,' › ').replace(/^./,c=>c.toUpperCase())}
function render(){status.textContent='';document.querySelectorAll('nav button').forEach(b=>{b.classList.toggle('active',Number(b.dataset.step)===step);b.setAttribute('aria-current',Number(b.dataset.step)===step?'step':'false')});content.replaceChildren();
const title=element('h2',step===0?'The essentials':step===1?'Advanced settings':'Ready to go');content.append(title,element('p',step===0?'Choose the features you use most. Existing user settings are selected.':step===1?'Fine-tune every Lugo setting. You can skip this step and return later.':'Save your choices and start working. You can reopen this page from the command palette.','intro'));
if(step<2)for(const group of groups){const items=group.items.filter(i=>step===0?i.main:!i.main);if(!items.length)continue;content.append(element('h3',group.title));const grid=element('div',null,'grid');for(const item of items){const card=element('div',null,'setting'), label=element('label'), name=element('span',labelFor(item.key));let input;if(item.type==='boolean'){input=document.createElement('input');input.type='checkbox';input.checked=values[item.key]===true;input.addEventListener('change',()=>values[item.key]=input.checked);label.append(input,name)}else{label.append(name);input=document.createElement(item.type==='array'||item.type==='object'?'textarea':'input');if(item.type==='integer'){input.type='number';if(item.minimum!==undefined)input.min=item.minimum}input.value=typeof values[item.key]==='object'?JSON.stringify(values[item.key],null,2):values[item.key]??'';input.addEventListener('input',()=>{values[item.key]=input.value});label.append(input)}card.append(label);if(item.description)card.append(element('p',item.description.replace(/[#\x60*]/g,'')));grid.append(card)}content.append(grid)}
const actions=element('div',null,'actions');function action(text,fn,secondary){const b=element('button',text,secondary?'secondary':'');b.type='button';b.onclick=fn;actions.append(b)}if(step>0)action('Back',()=>{step--;render()},true);if(step===0){action('Continue',()=>{step=1;render()});action('Skip advanced',()=>{step=2;render()},true)}if(step===1){action('Continue',()=>{step=2;render()});action('Skip advanced',()=>{step=2;render()},true)}if(step===2)action('Save and finish',save);content.append(actions)}
function save(){const changes={};for(const item of groups.flatMap(g=>g.items)){let value=values[item.key];try{if((item.type==='array'||item.type==='object')&&typeof value==='string')value=JSON.parse(value);if(item.type==='integer'&&typeof value==='string'){if(value.trim()==='')throw Error('Enter a number');value=Number(value)}if(JSON.stringify(value)!==JSON.stringify(item.value))changes[item.key]=value}catch(e){status.textContent='Invalid value for '+item.key+': '+e.message;return}}vscode.postMessage({type:'save',changes})}
document.querySelectorAll('nav button').forEach(b=>b.onclick=()=>{step=Number(b.dataset.step);render()});window.addEventListener('message',e=>{if(e.data.type==='error')status.textContent=e.data.message});render();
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
		current.webview.html = page(settings(config), nonce, current.webview.cspSource);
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
