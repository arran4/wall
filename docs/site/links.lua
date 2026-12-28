-- Markdown links keep working on GitHub, while the Pages site has HTML files.
function Link(link)
  if not link.target:match("^%a[%w+.-]*:") and not link.target:match("^//") then
    link.target = link.target:gsub("^docs/", ""):gsub("%.md#", ".html#"):gsub("%.md$", ".html")
  end
  return link
end
