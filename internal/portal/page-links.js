const picker = document.getElementById('page-link-picker');
const target = document.getElementById('page-link-target');
const insert = document.getElementById('page-link-insert');
const content = document.getElementById('page-content');

function updateInsertButton() {
  insert.disabled = !target.value;
}

target.addEventListener('change', updateInsertButton);
insert.addEventListener('click', () => {
  const option = target.selectedOptions[0];
  const label = option.textContent.replace(/[\\\[\]`*_&<>]/g, '\\$&');
  const link = '[' + label + '](' + option.value + ')';
  content.setRangeText(link, content.selectionStart, content.selectionEnd, 'end');
  content.focus();
});
updateInsertButton();
picker.hidden = false;
