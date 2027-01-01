// Prefix suggestions are local completions, never changes to the saved query.
// The authoritative formula still goes through the existing server parser.
const fields=[
 ["Text","Substring, e.g. cat includes catfish"],
 ["Word","Whole token, e.g. cat includes cats"],
 ["ExactWord","Exact whole token, e.g. cat excludes cats"]
];

export function wordQuerySuggestions(value,cursor){
 const before=value.slice(0,cursor);
 if(!before.trimStart().startsWith("="))return [];
 // Avoid completing quoted operands; backslash escapes are significant.
 let quoted=false,escaped=false;
 const groups=[];let identifier="";
 for(const char of before){
  if(escaped){escaped=false;continue}
  if(quoted&&char==="\\"){escaped=true;continue}
  if(char==='"'){quoted=!quoted;continue}
  if(quoted)continue;
  if(/[A-Za-z.]/.test(char)){identifier+=char;continue}
  if(char==="("){groups.push(identifier.toLowerCase());identifier="";continue}
  if(char===")"){groups.pop();identifier="";continue}
  if(!/\s/.test(char))identifier="";
  else if(identifier)identifier="";
 }
 if(quoted||groups.some(group=>group&&!/^(and|or|not)$/.test(group)))return [];
 const partial=before.match(/[A-Za-z.]*$/)[0],start=cursor-partial.length;
 const prefix=before.slice(0,start);
 if(!/[=(\s]$/.test(prefix))return [];
 // Do not turn text inside an existing operand into a nested predicate.
 const site=prefix.match(/([A-Za-z.]+)\(\s*$/);
 if(site&&!/^(and|or|not)$/i.test(site[1]))return [];
 // Replace only the identifier being typed; if a call already follows,
 // leave it alone rather than inserting a duplicate parenthesis.
 const suffix=value.slice(cursor).match(/^[A-Za-z.]*/)[0];
 const end=cursor+suffix.length;
 if(/^\s*\(/.test(value.slice(end)))return [];
 return fields.filter(([name])=>name.toLowerCase().startsWith(partial.toLowerCase())).map(([name,help])=>{
  const inserted=name+"(cat)";
  return {name,help,value:value.slice(0,start)+inserted+value.slice(end),start:start+name.length+1,end:start+name.length+4};
 });
}

export function installWordQuerySuggestions(doc){
 let input=null,items=[],panel=null;
 function close(){
  if(input)input.removeAttribute("aria-expanded");
  panel?.remove();panel=null;input=null;items=[];
 }
 function accept(item){
  const target=input;if(!target)return;
  close();target.value=item.value;target.focus();target.setSelectionRange(item.start,item.end);
  target.dispatchEvent(new Event("input",{bubbles:true}));
 }
 function update(target){
  if(!target.matches?.("[data-word-query]")||target.selectionStart!==target.selectionEnd){close();return}
  const found=wordQuerySuggestions(target.value,target.selectionStart);close();
  if(!found.length)return;
  input=target;items=found;panel=doc.createElement("div");panel.className="word-query-suggestions";
  panel.setAttribute("role","group");panel.setAttribute("aria-label","Search predicate suggestions");
  const rect=input.getBoundingClientRect(),width=Math.min(Math.max(rect.width,280),doc.documentElement.clientWidth-16);
  panel.style.width=width+"px";panel.style.left=Math.min(rect.left,doc.documentElement.clientWidth-width-8)+"px";panel.style.top=rect.bottom+"px";
  for(const item of items){
   const button=doc.createElement("button");button.type="button";button.textContent=item.name+"(...) — "+item.help;
   button.addEventListener("click",()=>accept(item));panel.append(button);
  }
  doc.body.append(panel);
  input.setAttribute("aria-expanded","true");
 }
 doc.addEventListener("input",event=>{if(event.isComposing)return;update(event.target)});
 doc.addEventListener("focusin",event=>{if(panel?.contains(event.target))return;if(event.target.matches?.("[data-word-query]"))update(event.target);else close()});
 doc.addEventListener("keydown",event=>{
  if(!panel)return;
  if(event.key==="Escape"){event.preventDefault();const target=input;close();target?.focus();close();return}
  const buttons=[...panel.querySelectorAll("button")],index=buttons.indexOf(doc.activeElement);
  if(event.key==="Enter"&&index>=0){event.preventDefault();accept(items[index]);return}
  if(event.key==="ArrowDown"&&(event.target===input||index>=0)){event.preventDefault();buttons[(index+1)%buttons.length]?.focus()}
  else if(event.key==="ArrowUp"&&index>=0){event.preventDefault();if(index===0)input?.focus();else buttons[index-1]?.focus()}
  else if(event.key==="Tab"&&event.target===input&&!event.shiftKey){event.preventDefault();buttons[0]?.focus()}
 });
 doc.addEventListener("pointerdown",event=>{if(panel&&!panel.contains(event.target)&&event.target!==input)close()});
 doc.addEventListener("scroll",()=>close(),true);
 doc.defaultView?.addEventListener("resize",close);
}
